package mcp_test

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/lgc202/ingate/internal/adminapi/repository/mcp"
	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
)

func TestDiscoverToolsPreservesContextCauseAndHidesUpstreamBody(t *testing.T) {
	const diagnostic = "secret-upstream-diagnostic"
	var calls atomic.Int32
	unblock := make(chan struct{})
	peer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		switch r.URL.Path {
		case "/slow":
			select {
			case <-r.Context().Done():
			case <-unblock:
			}
		default:
			if r.Header.Get("X-API-Key") != "Token "+diagnostic {
				t.Error("catalog request is missing the configured authentication header")
			}

			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(diagnostic))
		}
	}))
	t.Cleanup(peer.Close)
	t.Cleanup(func() { close(unblock) })

	port := peer.Listener.Addr().(*net.TCPAddr).Port
	endpoint := gatewayv1alpha1.Endpoint{Address: "127.0.0.1", Port: int32(port), Weight: 1}

	t.Run("canceled context", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		cancel()

		before := calls.Load()
		_, err := mcp.DiscoverTools(ctx, endpoint, nil, "/mcp", "", "")
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("DiscoverTools(canceled) error = %v, want context.Canceled", err)
		}

		if got := calls.Load() - before; got != 0 {
			t.Errorf("DiscoverTools(canceled) upstream calls = %d, want 0", got)
		}
	})

	t.Run("deadline exceeded", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
		defer cancel()

		_, err := mcp.DiscoverTools(ctx, endpoint, nil, "/slow", "", "")
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("DiscoverTools(timeout) error = %v, want context.DeadlineExceeded", err)
		}
	})

	t.Run("upstream error hides response body", func(t *testing.T) {
		_, err := mcp.DiscoverTools(t.Context(), endpoint, nil, "/fail", "X-API-Key", "Token "+diagnostic)
		if err == nil {
			t.Fatal("DiscoverTools(upstream error) error = nil, want non-nil")
		}

		if !strings.Contains(err.Error(), "HTTP status 500") || strings.Contains(err.Error(), diagnostic) {
			t.Errorf("DiscoverTools(upstream error) = %q, want HTTP status without upstream response body", err.Error())
		}
	})
}
