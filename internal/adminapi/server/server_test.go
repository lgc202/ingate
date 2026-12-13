package server

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	kratosmiddleware "github.com/go-kratos/kratos/v3/middleware"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"
	"google.golang.org/protobuf/types/known/durationpb"

	adminv1 "github.com/lgc202/ingate/api/admin/v1"
	"github.com/lgc202/ingate/internal/adminapi/conf"
)

func TestBusinessHTTPDoesNotExposeDefaultMux(t *testing.T) {
	previous := http.DefaultServeMux
	http.DefaultServeMux = http.NewServeMux()
	t.Cleanup(func() { http.DefaultServeMux = previous })

	calls := 0
	http.HandleFunc("/unintended-debug/", func(w http.ResponseWriter, _ *http.Request) {
		calls++
		w.WriteHeader(http.StatusOK)
	})

	httpServer := newHTTP(&conf.Server_HTTP{Addr: "127.0.0.1:0", Timeout: durationpb.New(5 * time.Second)})
	response := httptest.NewRecorder()
	httpServer.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/unintended-debug/", nil))

	if response.Code != http.StatusNotFound || calls != 0 {
		t.Errorf("unregistered business path = status %d/default mux calls %d, want 404/0", response.Code, calls)
	}
}

func TestGRPCServerSanitizesUnmappedErrors(t *testing.T) {
	const rawSecret = "postgres://ingate:super-secret@127.0.0.1/ingate"
	middlewares := newMiddlewareChain(
		slog.New(slog.NewTextHandler(io.Discard, nil)),
		func(next kratosmiddleware.Handler) kratosmiddleware.Handler { return next },
	)
	grpcServer := newGRPC(
		&conf.Server_GRPC{Addr: "127.0.0.1:0", Timeout: durationpb.New(5 * time.Second)},
		middlewares...,
	)
	adminv1.RegisterNamespaceServiceServer(grpcServer, failingNamespaceServer{err: errors.New(rawSecret)})

	listener := bufconn.Listen(1024 * 1024)
	done := make(chan error, 1)
	go func() {
		done <- grpcServer.Serve(listener)
	}()

	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = grpcServer.Stop(ctx)
		<-done
	})

	conn, err := grpc.NewClient(
		"passthrough:///bufnet",
		grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) {
			return listener.DialContext(ctx)
		}),
	)
	if err != nil {
		t.Fatalf("create gRPC client: %v", err)
	}

	t.Cleanup(func() { _ = conn.Close() })

	_, err = adminv1.NewNamespaceServiceClient(conn).ListNamespaces(t.Context(), &adminv1.ListNamespacesRequest{})
	if status.Code(err) != codes.Internal {
		t.Fatalf("gRPC unmapped error code = %s, want Internal; err = %v", status.Code(err), err)
	}

	if strings.Contains(status.Convert(err).Proto().String(), rawSecret) {
		t.Errorf("gRPC unmapped error leaked raw internal text: %v", err)
	}
}

type failingNamespaceServer struct {
	adminv1.UnimplementedNamespaceServiceServer
	err error
}

func (s failingNamespaceServer) ListNamespaces(
	context.Context,
	*adminv1.ListNamespacesRequest,
) (*adminv1.ListNamespacesReply, error) {
	return nil, s.err
}
