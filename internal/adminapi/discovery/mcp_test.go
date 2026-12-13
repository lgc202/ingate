package discovery

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestDiscoverMCPToolsPreservesContextCauseAndHidesUpstreamBody(t *testing.T) {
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

	backend := testBackend(peer)

	t.Run("canceled context", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		cancel()

		before := calls.Load()
		_, err := DiscoverMCPTools(ctx, backend, "/mcp", "", "")
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("DiscoverMCPTools(canceled) error = %v, want context.Canceled", err)
		}

		if got := calls.Load() - before; got != 0 {
			t.Errorf("DiscoverMCPTools(canceled) upstream calls = %d, want 0", got)
		}
	})

	t.Run("deadline exceeded", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
		defer cancel()

		_, err := DiscoverMCPTools(ctx, backend, "/slow", "", "")
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("DiscoverMCPTools(timeout) error = %v, want context.DeadlineExceeded", err)
		}
	})

	t.Run("upstream error hides response body", func(t *testing.T) {
		_, err := DiscoverMCPTools(t.Context(), backend, "/fail", "X-API-Key", "Token "+diagnostic)
		if err == nil {
			t.Fatal("DiscoverMCPTools(upstream error) error = nil, want non-nil")
		}

		if !strings.Contains(err.Error(), "HTTP status 500") || strings.Contains(err.Error(), diagnostic) {
			t.Errorf("DiscoverMCPTools(upstream error) = %q, want HTTP status without upstream response body", err.Error())
		}
	})
}
