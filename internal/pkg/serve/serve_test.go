package serve

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/health"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"
)

type panicHealthServer struct {
	healthpb.UnimplementedHealthServer
}

func (panicHealthServer) Check(context.Context, *healthpb.HealthCheckRequest) (*healthpb.HealthCheckResponse, error) {
	panic("secret=do-not-expose")
}

func (panicHealthServer) Watch(*healthpb.HealthCheckRequest, grpc.ServerStreamingServer[healthpb.HealthCheckResponse]) error {
	panic("secret=stream-do-not-expose")
}

func TestRunSkipsNilAndCancelsSiblingsOnFailure(t *testing.T) {
	if err := Run(t.Context(), nil); err != nil {
		t.Fatalf("Run(nil) error = %v, want nil", err)
	}

	boom := errors.New("boom")
	var siblingCanceled atomic.Bool
	err := Run(
		t.Context(),
		nil,
		RunnerFunc(func(context.Context) error { return boom }),
		RunnerFunc(func(ctx context.Context) error {
			<-ctx.Done()
			siblingCanceled.Store(true)

			return nil
		}),
	)
	if !errors.Is(err, boom) {
		t.Errorf("Run() error = %v, want %v", err, boom)
	}

	if !siblingCanceled.Load() {
		t.Error("sibling runner was not canceled after peer exited")
	}
}

func TestHTTPServerRunAndForceCloseOnTimeout(t *testing.T) {
	t.Run("graceful shutdown", func(t *testing.T) {
		listener, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatalf("listen: %v", err)
		}

		srv := NewHTTPServer(HTTPConfig{
			Name:     "test HTTP",
			Listener: listener,
		}, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusNoContent)
		}))

		if srv.Addr() != listener.Addr().String() {
			t.Errorf("Addr() = %q, want %q", srv.Addr(), listener.Addr().String())
		}

		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan error, 1)
		go func() {
			done <- srv.Run(ctx)
		}()

		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://"+listener.Addr().String()+"/ping", nil)
		if err != nil {
			t.Fatalf("new request: %v", err)
		}

		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			cancel()
			t.Fatalf("do request: %v", err)
		}

		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusNoContent {
			t.Errorf("status = %d, want 204", resp.StatusCode)
		}

		cancel()
		if err := <-done; err != nil {
			t.Errorf("Run() shutdown error = %v, want nil", err)
		}
	})

	t.Run("h2c serves prior-knowledge HTTP/2", func(t *testing.T) {
		listener, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatalf("listen: %v", err)
		}

		var gotProto atomic.Value
		srv := NewHTTPServer(HTTPConfig{
			Name:     "test H2C",
			Listener: listener,
			H2C:      true,
		}, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			gotProto.Store(r.Proto)
			w.WriteHeader(http.StatusNoContent)
		}))

		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan error, 1)
		go func() {
			done <- srv.Run(ctx)
		}()

		t.Cleanup(func() {
			cancel()
			if err := <-done; err != nil {
				t.Errorf("Run() shutdown error = %v, want nil", err)
			}
		})

		var clientProtocols http.Protocols
		clientProtocols.SetUnencryptedHTTP2(true)
		client := &http.Client{
			Transport: &http.Transport{
				Protocols: &clientProtocols,
			},
		}

		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://"+listener.Addr().String()+"/h2c", nil)
		if err != nil {
			t.Fatalf("new request: %v", err)
		}

		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("do H2C request: %v", err)
		}

		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusNoContent {
			t.Errorf("status = %d, want 204", resp.StatusCode)
		}

		if proto, _ := gotProto.Load().(string); proto != "HTTP/2.0" {
			t.Errorf("request proto = %q, want HTTP/2.0", proto)
		}
	})

	t.Run("forced close cancels in-flight request context", func(t *testing.T) {
		listener, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatalf("listen: %v", err)
		}

		started := make(chan struct{})
		canceled := make(chan struct{})
		srv := NewHTTPServer(HTTPConfig{
			Name:            "test slow HTTP",
			Listener:        listener,
			ShutdownTimeout: 25 * time.Millisecond,
		}, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			close(started)
			<-r.Context().Done()
			close(canceled)
			w.WriteHeader(http.StatusServiceUnavailable)
		}))

		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan error, 1)
		go func() {
			done <- srv.Run(ctx)
		}()

		go func() {
			req, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://"+listener.Addr().String(), nil)
			resp, err := http.DefaultClient.Do(req)
			if err == nil {
				_ = resp.Body.Close()
			}
		}()

		<-started
		cancel()

		select {
		case <-canceled:
		case <-time.After(time.Second):
			t.Fatal("in-flight HTTP request context was not canceled on shutdown timeout")
		}

		if err := <-done; err != nil {
			t.Errorf("Run() forced shutdown error = %v, want nil", err)
		}
	})

	t.Run("invalid addr fails fast", func(t *testing.T) {
		srv := NewHTTPServer(HTTPConfig{Addr: ":-1"}, http.NewServeMux())
		if err := srv.Run(t.Context()); err == nil {
			t.Fatal("Run(invalid addr) error = nil, want listen error")
		}
	})
}

func TestGRPCServerRunAndRecovery(t *testing.T) {
	t.Run("serve and graceful shutdown", func(t *testing.T) {
		listener := bufconn.Listen(32 * 1024)
		srv := NewGRPCServer(GRPCConfig{
			Name:     "test gRPC",
			Listener: listener,
		}, func(r grpc.ServiceRegistrar) {
			healthpb.RegisterHealthServer(r, health.NewServer())
		})

		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan error, 1)
		go func() {
			done <- srv.Run(ctx)
		}()

		conn := dialBufconn(t, listener)
		resp, err := healthpb.NewHealthClient(conn).Check(t.Context(), &healthpb.HealthCheckRequest{})
		if err != nil || resp.GetStatus() != healthpb.HealthCheckResponse_SERVING {
			cancel()
			t.Fatalf("Check() = (%v, %v), want SERVING", resp, err)
		}

		cancel()
		if err := <-done; err != nil {
			t.Errorf("Run() shutdown error = %v, want nil", err)
		}
	})

	t.Run("recovery redacts unary and stream panics", func(t *testing.T) {
		var logs bytes.Buffer
		logger := slog.New(slog.NewJSONHandler(&logs, nil))
		listener := bufconn.Listen(32 * 1024)
		srv := NewGRPCServer(GRPCConfig{
			Name:     "panic gRPC",
			Listener: listener,
			Logger:   logger,
			Options:  GRPCRecoveryOptions(logger, "redacted internal error"),
		}, func(r grpc.ServiceRegistrar) {
			healthpb.RegisterHealthServer(r, panicHealthServer{})
		})

		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan error, 1)
		go func() {
			done <- srv.Run(ctx)
			close(done)
		}()

		t.Cleanup(func() {
			cancel()
			<-done
		})

		conn := dialBufconn(t, listener)
		client := healthpb.NewHealthClient(conn)

		_, err := client.Check(t.Context(), &healthpb.HealthCheckRequest{})
		if status.Code(err) != codes.Internal || status.Convert(err).Message() != "redacted internal error" {
			t.Errorf("unary panic error = %v, want redacted Internal", err)
		}

		stream, err := client.Watch(t.Context(), &healthpb.HealthCheckRequest{})
		if err != nil {
			t.Fatalf("Watch() error = %v", err)
		}

		_, err = stream.Recv()
		if status.Code(err) != codes.Internal || status.Convert(err).Message() != "redacted internal error" {
			t.Errorf("stream panic error = %v, want redacted Internal", err)
		}

		cancel()
		<-done

		output := logs.String()
		if !strings.Contains(output, "secret=do-not-expose") || !strings.Contains(output, "secret=stream-do-not-expose") || strings.Count(output, `"stack":"goroutine`) != 2 {
			t.Errorf("panic logs = %q, want both panic values and stacks", output)
		}
	})

	t.Run("invalid addr fails fast", func(t *testing.T) {
		srv := NewGRPCServer(GRPCConfig{Addr: ":-1", Logger: slog.New(slog.NewTextHandler(io.Discard, nil))}, nil)
		if err := srv.Run(t.Context()); err == nil {
			t.Fatal("Run(invalid addr) error = nil, want listen error")
		}
	})
}

func dialBufconn(t *testing.T, listener *bufconn.Listener) *grpc.ClientConn {
	t.Helper()

	conn, err := grpc.NewClient(
		"passthrough:///bufconn",
		grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) {
			return listener.DialContext(ctx)
		}),
	)
	if err != nil {
		t.Fatalf("dial bufconn: %v", err)
	}

	t.Cleanup(func() {
		if err := conn.Close(); err != nil {
			t.Error(err)
		}
	})

	return conn
}
