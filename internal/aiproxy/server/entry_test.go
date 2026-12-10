package server

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/lgc202/ingate/internal/aiproxy/errno"
	"github.com/lgc202/ingate/internal/aiproxy/pkg/apischema/openai"
	"github.com/lgc202/ingate/internal/pkg/accesslog"
	"github.com/lgc202/ingate/internal/pkg/aidataplane"
)

type entryBody struct {
	*strings.Reader
	read bool
}

func TestModelEntryRejectsInvalidHeadersBeforeBodyRead(t *testing.T) {
	for _, tt := range []struct {
		name  string
		ports []string
		hosts []string
	}{
		{name: "missing port", hosts: []string{"gateway/team-a/public/listener/api"}},
		{name: "missing host", ports: []string{"8080"}},
		{name: "combined port", ports: []string{"8080,9090"}, hosts: []string{"host"}},
		{name: "empty host", ports: []string{"8080"}, hosts: []string{""}},
		{name: "zero port", ports: []string{"0"}, hosts: []string{"host"}},
		{name: "overflow port", ports: []string{"65536"}, hosts: []string{"host"}},
		{name: "invalid port", ports: []string{"http"}, hosts: []string{"host"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			body := &entryBody{Reader: strings.NewReader(`{"model":"coding"}`)}
			request := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", body)
			for _, port := range tt.ports {
				request.Header.Add(aidataplane.ListenerPortHeader, port)
			}

			for _, host := range tt.hosts {
				request.Header.Add(aidataplane.HostNameHeader, host)
			}

			called := false
			next := http.HandlerFunc(func(http.ResponseWriter, *http.Request) { called = true })
			response := httptest.NewRecorder()

			trustedEntry(errno.ErrInvalidModelEntry, encodeModelError)(next).ServeHTTP(response, request)

			if response.Code != http.StatusBadRequest || called || body.read {
				t.Errorf("modelEntry(%s) status/next/body = %d/%t/%t, want 400/false/false", tt.name, response.Code, called, body.read)
			}

			if response.Header().Get("Content-Type") != "application/json" {
				t.Errorf("modelEntry(%s) Content-Type = %q, want application/json", tt.name, response.Header().Get("Content-Type"))
			}

			want := map[string]any{"error": map[string]any{
				"message": "invalid model entry", "type": "invalid_request_error", "param": nil, "code": "INVALID_MODEL_ENTRY",
			}}
			if diff := cmp.Diff(want, decodeModelError(t, response)); diff != "" {
				t.Errorf("modelEntry(%s) response mismatch (-want +got):\n%s", tt.name, diff)
			}
		})
	}
}

func (b *entryBody) Read(p []byte) (int, error) {
	b.read = true

	return b.Reader.Read(p)
}

func TestServerDispatchesProtocolBeforeRouting(t *testing.T) {
	logger := slog.New(slog.DiscardHandler)
	report := &testAccessLogReporter{}
	transport := authenticationTestTransport(func(*http.Request) (*http.Response, error) {
		t.Error("unexpected upstream call")

		return nil, errors.New("unexpected upstream call")
	})
	server := newModelLoggingServer(t, nil, logger, transport, report)
	for _, tt := range []struct {
		name, method, path string
		protocols          []string
		status             int
		modelCode          string
		allow              string
		wantMCPLog         bool
	}{
		{name: "unknown model path", method: http.MethodPost, path: "/mcp", protocols: []string{"model"}, status: 404, modelCode: "MODEL_OPERATION_NOT_FOUND"},
		{name: "invalid model method", method: http.MethodGet, path: aidataplane.ModelResponsesPath, protocols: []string{"model"}, status: 405, modelCode: "MODEL_METHOD_NOT_ALLOWED", allow: "POST"},
		{name: "MCP keeps model path", method: http.MethodGet, path: aidataplane.ModelResponsesPath, protocols: []string{"mcp"}, status: 405, allow: "POST", wantMCPLog: true},
		{name: "missing marker", method: http.MethodPost, path: aidataplane.ModelResponsesPath, status: 400, modelCode: "INVALID_ENTRY_PROTOCOL"},
		{name: "invalid marker", method: http.MethodPost, path: aidataplane.ModelResponsesPath, protocols: []string{"other"}, status: 400, modelCode: "INVALID_ENTRY_PROTOCOL"},
		{name: "multiple markers", method: http.MethodPost, path: aidataplane.ModelResponsesPath, protocols: []string{"model", "mcp"}, status: 400, modelCode: "INVALID_ENTRY_PROTOCOL"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			report.mcpEvent = nil
			body := &entryBody{Reader: strings.NewReader("unread")}
			request := httptest.NewRequest(tt.method, tt.path, body)
			for _, value := range tt.protocols {
				request.Header.Add(aidataplane.EntryProtocolHeader, value)
			}

			request.Header.Set(aidataplane.ListenerPortHeader, "8080")
			request.Header.Set(aidataplane.HostNameHeader, "gateway/team-a/public/listener/api")
			request.Header.Set("X-Request-ID", "9dd9f723-e5cb-4c1a-bb47-47af8a2c077e")
			request.Header.Set(accesslog.StartTimeHeader, time.Now().Format(time.RFC3339Nano))
			response := httptest.NewRecorder()

			server.ServeHTTP(response, request)

			if response.Code != tt.status || response.Header().Get("Allow") != tt.allow || body.read ||
				(report.mcpEvent != nil) != tt.wantMCPLog {
				t.Errorf("status=%d allow=%q body read=%t MCP log=%v, want status %d allow %q, unread body, MCP log=%t",
					response.Code, response.Header().Get("Allow"), body.read, report.mcpEvent, tt.status, tt.allow, tt.wantMCPLog)
			}

			if tt.wantMCPLog {
				if !strings.Contains(response.Body.String(), `"jsonrpc":"2.0"`) {
					t.Errorf("MCP error body = %s", response.Body)
				}

				return
			}

			var result openai.ErrorResponse
			if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil {
				t.Fatal(err)
			}

			if result.Error.Code == nil || *result.Error.Code != tt.modelCode || result.Error.Type != "invalid_request_error" {
				t.Errorf("OpenAI error body = %s, want %s", response.Body, tt.modelCode)
			}
		})
	}
}

func TestInterruptedResponseDistinguishesDeadlineFromCancellation(t *testing.T) {
	canceled, stop := context.WithCancel(t.Context())
	stop()
	expired, cancel := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
	defer cancel()

	if got := interruptionReason(canceled); got != errno.ErrRequestCanceled.Reason {
		t.Errorf("canceled interruption reason = %q, want %q", got, errno.ErrRequestCanceled.Reason)
	}

	if got := interruptionReason(expired); got != errno.ErrDeadlineExceeded.Reason {
		t.Errorf("deadline interruption reason = %q, want %q", got, errno.ErrDeadlineExceeded.Reason)
	}

	if got := interruptionReason(t.Context()); got != "RESPONSE_INTERRUPTED" {
		t.Errorf("upstream interruption reason = %q, want RESPONSE_INTERRUPTED", got)
	}
}
