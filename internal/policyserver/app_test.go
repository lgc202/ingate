//go:build unix

package policyserver

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	descriptorpb "github.com/envoyproxy/go-control-plane/envoy/extensions/common/ratelimit/v3"
	envoyrls "github.com/envoyproxy/go-control-plane/envoy/service/ratelimit/v3"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"

	policyv1 "github.com/lgc202/ingate/internal/pkg/rpc/gen/policy/v1"
	"github.com/lgc202/ingate/internal/pkg/unixsocket"
)

const testPanicValue = "password=do-not-log"

type blockingService struct {
	envoyrls.UnimplementedRateLimitServiceServer
	started  chan struct{}
	release  chan struct{}
	canceled chan struct{}
}

type closingListener struct {
	net.Listener
	closed chan struct{}
}

type panicService struct {
	envoyrls.UnimplementedRateLimitServiceServer
}

func (s *blockingService) ShouldRateLimit(ctx context.Context, _ *envoyrls.RateLimitRequest) (*envoyrls.RateLimitResponse, error) {
	close(s.started)
	select {
	case <-s.release:
		return &envoyrls.RateLimitResponse{OverallCode: envoyrls.RateLimitResponse_OK}, nil
	case <-ctx.Done():
		close(s.canceled)
		return nil, ctx.Err()
	}
}

func (l *closingListener) Close() error {
	err := l.Listener.Close()
	close(l.closed)

	return err
}

func (panicService) ShouldRateLimit(_ context.Context, req *envoyrls.RateLimitRequest) (*envoyrls.RateLimitResponse, error) {
	if req.GetDomain() == "panic" {
		panic(testPanicValue)
	}

	return &envoyrls.RateLimitResponse{OverallCode: envoyrls.RateLimitResponse_OK}, nil
}

func TestRunRecoversStaleSocketAndHoldsInstanceLock(t *testing.T) {
	redis := miniredis.RunT(t)
	dir, err := os.MkdirTemp("/tmp", "ingate-policy-server-")
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() {
		if err := os.RemoveAll(dir); err != nil {
			t.Error(err)
		}
	})

	socket := filepath.Join(dir, "rls.sock")
	stale, err := net.ListenUnix("unix", &net.UnixAddr{Name: socket, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}

	stale.SetUnlinkOnClose(false)
	if err := stale.Close(); err != nil {
		t.Fatal(err)
	}

	config := filepath.Join(dir, "policy-server.yaml")
	data := fmt.Sprintf("server:\n  socket: %s\n  max_concurrent_rls: 2\n  shutdown_timeout: 1s\nredis:\n  addrs: [%s]\n  ping_timeout: 1s\n", socket, redis.Addr())
	if err := os.WriteFile(config, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
	defer cancel()
	runCtx, stop := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() {
		done <- Run(runCtx, config)
		close(done)
	}()
	t.Cleanup(func() {
		stop()
		<-done
	})

	client := newPolicyClient(t, func(ctx context.Context, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", socket)
	})
	response, err := client.ShouldRateLimit(ctx, &envoyrls.RateLimitRequest{
		Domain: "ingate",
		Descriptors: []*descriptorpb.RateLimitDescriptor{{Entries: []*descriptorpb.RateLimitDescriptor_Entry{
			{Key: "v", Value: "1"}, {Key: "scope", Value: "http_route"}, {Key: "ns", Value: "team-a"},
			{Key: "route", Value: "api"}, {Key: "rule", Value: "steady"}, {Key: "unit", Value: "minute"},
			{Key: "limit", Value: "2"},
		}}},
	}, grpc.WaitForReady(true))
	if err != nil || response.GetOverallCode() != envoyrls.RateLimitResponse_OK || len(redis.Keys()) != 1 {
		t.Fatalf("RLS on recovered socket = %v, %v, Redis keys %v, want allowed and one counter", response, err, redis.Keys())
	}

	checkConn, err := grpc.NewClient(
		"passthrough:///policy-check-test",
		grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "unix", socket)
		}),
	)
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = checkConn.Close() })

	checkReply, err := policyv1.NewRateLimitServiceClient(checkConn).CheckLimits(ctx, &policyv1.CheckLimitsRequest{
		Targets: []*policyv1.LimitTarget{{
			Scope:     policyv1.LimitScope_LIMIT_SCOPE_MODEL_ROUTE,
			Namespace: "team-a",
			SubjectId: "chat",
			Rules:     []*policyv1.LimitRule{{Name: "rpm", Window: policyv1.LimitWindow_LIMIT_WINDOW_MINUTE, Limit: 2, Hits: 1}},
		}},
	}, grpc.WaitForReady(true))
	if err != nil || !checkReply.GetAllowed() {
		t.Fatalf("CheckLimits on same policy socket = %v, %v, want allowed", checkReply, err)
	}

	if second, err := unixsocket.Listen(socket); err == nil {
		_ = second.Close()
		t.Fatal("Listen() succeeded while policy was running")
	}

	stop()
	if err := <-done; err != nil {
		t.Fatalf("Run() error = %v, want nil on shutdown", err)
	}

	if _, err := os.Lstat(socket); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("socket stat after shutdown = %v, want no socket", err)
	}

	listener, err := unixsocket.Listen(socket)
	if err != nil {
		t.Fatalf("Listen() after shutdown = %v, want released lock", err)
	}

	if err := listener.Close(); err != nil {
		t.Error(err)
	}
}

func TestServeDrainsOrCancelsInflightRPC(t *testing.T) {
	tests := []struct {
		name    string
		timeout time.Duration
		drain   bool
	}{
		{name: "graceful drain", timeout: 2 * time.Second, drain: true},
		{name: "forced stop", timeout: 25 * time.Millisecond},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			service := &blockingService{started: make(chan struct{}), release: make(chan struct{}), canceled: make(chan struct{})}
			log := slog.New(slog.DiscardHandler)
			srv := newServer(log, tt.timeout, func(r grpc.ServiceRegistrar) {
				envoyrls.RegisterRateLimitServiceServer(r, service)
			})
			listener := bufconn.Listen(16 * 1024)
			closing := &closingListener{Listener: listener, closed: make(chan struct{})}
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
			defer cancel()

			serveCtx, stop := context.WithCancel(ctx)
			defer stop()
			serveDone := make(chan error, 1)
			go func() { serveDone <- srv.Serve(serveCtx, closing) }()

			client := newPolicyClient(t, func(ctx context.Context, _ string) (net.Conn, error) {
				return listener.DialContext(ctx)
			})
			callDone := make(chan error, 1)
			go func() {
				response, err := client.ShouldRateLimit(ctx, &envoyrls.RateLimitRequest{})
				if err == nil && response.GetOverallCode() != envoyrls.RateLimitResponse_OK {
					err = errors.New("RPC completed without OK")
				}

				callDone <- err
			}()

			waitSignal(t, ctx, service.started, "RPC start")
			stop()
			if tt.drain {
				waitSignal(t, ctx, closing.closed, "listener shutdown")
				close(service.release)
			} else {
				waitSignal(t, ctx, service.canceled, "forced RPC cancellation")
			}

			select {
			case err := <-callDone:
				if tt.drain && err != nil {
					t.Errorf("in-flight RPC on graceful shutdown = %v, want success", err)
				}

				if !tt.drain && status.Code(err) != codes.Unavailable {
					t.Errorf("in-flight RPC on forced shutdown = %v, want unavailable", err)
				}
			case <-ctx.Done():
				t.Fatal("RPC did not end")
			}

			select {
			case err := <-serveDone:
				if err != nil {
					t.Errorf("serve() error = %v, want nil", err)
				}
			case <-ctx.Done():
				t.Fatal("serve() did not stop")
			}
		})
	}
}

func TestPolicyServerRecoversPanicsAndBoundsRequests(t *testing.T) {
	var logs bytes.Buffer
	srv := newServer(slog.New(slog.NewJSONHandler(&logs, nil)), time.Second, func(r grpc.ServiceRegistrar) {
		envoyrls.RegisterRateLimitServiceServer(r, panicService{})
	})
	grpcSrv := srv.Server()
	listener := bufconn.Listen(16 * 1024)
	done := make(chan error, 1)
	go func() { done <- grpcSrv.Serve(listener) }()
	t.Cleanup(func() {
		grpcSrv.Stop()
		if err := <-done; err != nil && !errors.Is(err, grpc.ErrServerStopped) {
			t.Error(err)
		}
	})

	client := newPolicyClient(t, func(ctx context.Context, _ string) (net.Conn, error) {
		return listener.DialContext(ctx)
	})
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()

	_, err := client.ShouldRateLimit(ctx, &envoyrls.RateLimitRequest{Domain: "panic"})
	if status.Code(err) != codes.Internal || strings.Contains(err.Error(), testPanicValue) {
		t.Errorf("panic RPC error = %v, want redacted Internal", err)
	}

	_, err = client.ShouldRateLimit(ctx, &envoyrls.RateLimitRequest{Domain: strings.Repeat("a", 1<<20)})
	if status.Code(err) != codes.ResourceExhausted {
		t.Errorf("oversized RPC error = %v, want ResourceExhausted", err)
	}

	response, err := client.ShouldRateLimit(ctx, &envoyrls.RateLimitRequest{Domain: "ingate"})
	if err != nil || response.GetOverallCode() != envoyrls.RateLimitResponse_OK {
		t.Errorf("RPC after panic = %v, %v, want OK", response, err)
	}

	grpcSrv.Stop()
	if output := logs.String(); !strings.Contains(output, `"panic":"`+testPanicValue+`"`) ||
		!strings.Contains(output, `"stack":"goroutine`) {
		t.Errorf("panic log = %q, want panic value and stack", output)
	}
}

func newPolicyClient(t *testing.T, dial func(context.Context, string) (net.Conn, error)) envoyrls.RateLimitServiceClient {
	t.Helper()
	conn, err := grpc.NewClient("passthrough:///policy-test", grpc.WithTransportCredentials(insecure.NewCredentials()), grpc.WithContextDialer(dial))
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() {
		if err := conn.Close(); err != nil {
			t.Error(err)
		}
	})

	return envoyrls.NewRateLimitServiceClient(conn)
}

func waitSignal(t *testing.T, ctx context.Context, signal <-chan struct{}, description string) {
	t.Helper()
	select {
	case <-signal:
	case <-ctx.Done():
		t.Fatalf("timed out waiting for %s", description)
	}
}
