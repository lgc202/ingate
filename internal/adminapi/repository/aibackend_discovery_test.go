package repository

import (
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
)

func TestDiscoverModels(t *testing.T) {
	peer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/v1/models" || r.Header.Get("Authorization") != "Bearer test-key" {
			t.Errorf("model discovery request = %s %s with auth present %t, want GET /v1/models with credentials",
				r.Method, r.URL.Path, r.Header.Get("Authorization") != "")
		}

		_, _ = fmt.Fprint(w, `{"data":[{"id":"reasoner","owned_by":"owner"},{"id":"chat"},{"id":"chat"},{"id":" "}]}`)
	}))
	t.Cleanup(peer.Close)
	backend := discoveryBackend(peer)

	got, err := DiscoverModels(t.Context(), gatewayv1alpha1.APISchema{}, backend, "Authorization", "Bearer test-key")
	if err != nil {
		t.Fatalf("DiscoverModels() error = %v, want nil", err)
	}

	want := []DiscoveredModel{{ID: "chat"}, {ID: "reasoner", OwnedBy: "owner"}}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("DiscoverModels() mismatch (-want +got):\n%s", diff)
	}
}

func TestDiscoverModelsSanitizesFailures(t *testing.T) {
	const private = "private upstream content"
	for _, tt := range []struct {
		name string
		code int
		body string
		want error
	}{
		{name: "unauthorized", code: http.StatusUnauthorized, body: private, want: ErrDiscoveryUnauthorized},
		{name: "redirect", code: http.StatusFound, want: ErrDiscoveryFailed},
		{name: "invalid JSON", code: http.StatusOK, body: private, want: ErrDiscoveryFailed},
		{name: "oversize", code: http.StatusOK, body: strings.Repeat(" ", maxDiscoveryBodyBytes) + private, want: ErrDiscoveryFailed},
	} {
		t.Run(tt.name, func(t *testing.T) {
			peer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/redirected" {
					t.Error("model discovery followed redirect")
				}

				w.Header().Set("Location", "/redirected")
				w.WriteHeader(tt.code)
				_, _ = fmt.Fprint(w, tt.body)
			}))
			t.Cleanup(peer.Close)

			_, err := DiscoverModels(t.Context(), gatewayv1alpha1.APISchema{}, discoveryBackend(peer), "", "")
			if !errors.Is(err, tt.want) || strings.Contains(err.Error(), private) {
				t.Errorf("DiscoverModels(%s) error = %v, want %v without upstream content", tt.name, err, tt.want)
			}
		})
	}
}

func discoveryBackend(peer *httptest.Server) gatewayv1alpha1.BackendSpec {
	return gatewayv1alpha1.BackendSpec{
		Endpoints: []gatewayv1alpha1.Endpoint{{Address: "127.0.0.1", Port: int32(peer.Listener.Addr().(*net.TCPAddr).Port)}},
	}
}
