package server

import (
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/lgc202/ingate/internal/pkg/aidataplane"
)

func TestModelListHTTP(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		loader := startModelLogLoader(t)
		logger := slog.New(slog.NewTextHandler(io.Discard, nil))
		server := newModelLoggingServer(t, loader, logger, modelLogTransport{forwardError: errors.New("unexpected upstream request")}, nil)

		for _, tt := range []struct {
			authorization string
			status        int
			challenge     string
			body          string
		}{
			{
				status: http.StatusOK,
				body:   `{"object":"list","data":[{"id":"coding","object":"model","created":1,"owned_by":"ingate"}]}`,
			},
			{
				authorization: "Bearer unknown-key",
				status:        http.StatusUnauthorized,
				challenge:     "Bearer",
				body:          `{"error":{"message":"invalid or expired API key","type":"invalid_request_error","param":null,"code":"MODEL_UNAUTHORIZED"}}`,
			},
		} {
			request := httptest.NewRequestWithContext(t.Context(), http.MethodGet, aidataplane.ModelListPath, nil)
			request.Header.Set(aidataplane.EntryProtocolHeader, "model")
			request.Header.Set(aidataplane.ListenerPortHeader, "8080")
			request.Header.Set(aidataplane.HostNameHeader, "gateway/team-a/public/listener/api")
			if tt.authorization != "" {
				request.Header.Set("Authorization", tt.authorization)
			}

			recorder := httptest.NewRecorder()
			server.ServeHTTP(recorder, request)

			if recorder.Code != tt.status || strings.TrimSpace(recorder.Body.String()) != tt.body {
				t.Errorf("GET models = %d %s, want %d %s", recorder.Code, recorder.Body, tt.status, tt.body)
			}

			if got := recorder.Header().Get("Cache-Control"); got != "private, no-store" {
				t.Errorf("Cache-Control = %q, want private, no-store", got)
			}

			if got := recorder.Header().Get("WWW-Authenticate"); got != tt.challenge {
				t.Errorf("WWW-Authenticate = %q, want %q", got, tt.challenge)
			}
		}
	})
}
