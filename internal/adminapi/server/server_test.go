package server

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	kratosmiddleware "github.com/go-kratos/kratos/v3/middleware"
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

func TestHTTPServerSanitizesUnmappedErrors(t *testing.T) {
	const rawSecret = "postgres://ingate:super-secret@127.0.0.1/ingate"
	middlewares := newMiddlewareChain(
		slog.New(slog.NewTextHandler(io.Discard, nil)),
		func(next kratosmiddleware.Handler) kratosmiddleware.Handler { return next },
	)
	httpServer := newHTTP(
		&conf.Server_HTTP{Addr: "127.0.0.1:0", Timeout: durationpb.New(5 * time.Second)},
		middlewares...,
	)
	adminv1.RegisterNamespaceServiceHTTPServer(httpServer, failingNamespaceServer{err: errors.New(rawSecret)})

	response := httptest.NewRecorder()
	httpServer.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/api/admin/v1/namespaces", nil))

	if response.Code != http.StatusInternalServerError {
		t.Fatalf("HTTP unmapped error status = %d, want 500; body = %s", response.Code, response.Body.String())
	}

	if strings.Contains(response.Body.String(), rawSecret) {
		t.Errorf("HTTP unmapped error leaked raw internal text: %s", response.Body.String())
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
