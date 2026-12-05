package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/lgc202/ingate/internal/aiproxy/handler"
	"github.com/lgc202/ingate/internal/aiproxy/pkg/aiconfig"
	"github.com/lgc202/ingate/internal/aiproxy/pkg/configtest"
	"github.com/lgc202/ingate/internal/aiproxy/service/mcpproxy"
	"github.com/lgc202/ingate/internal/aiproxy/service/modelproxy"
	"github.com/lgc202/ingate/internal/pkg/aidataplane"
)

type modelLogTransport struct {
	forwardError error
	streamError  error
}

type modelLogReadError struct {
	err error
}

type modelLogRecord struct {
	Level        string  `json:"level"`
	Message      string  `json:"msg"`
	Operation    string  `json:"operation"`
	ListenerPort int     `json:"listener_port"`
	Entry        string  `json:"entry"`
	Route        string  `json:"route"`
	Consumer     string  `json:"consumer"`
	Code         int     `json:"code"`
	Reason       string  `json:"reason"`
	Interrupted  bool    `json:"interrupted"`
	Latency      float64 `json:"latency"`
}

func (transport modelLogTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	_ = request.Body.Close()
	if transport.forwardError != nil {
		return nil, transport.forwardError
	}

	var body io.Reader = strings.NewReader("data: private-provider-event\n\n")
	if transport.streamError != nil {
		body = io.MultiReader(body, modelLogReadError{err: transport.streamError})
	}

	return &http.Response{
		StatusCode:    http.StatusOK,
		Header:        http.Header{"Content-Type": {"text/event-stream"}},
		Body:          io.NopCloser(body),
		ContentLength: -1,
	}, nil
}

func (reader modelLogReadError) Read([]byte) (int, error) {
	time.Sleep(50 * time.Millisecond)

	return 0, reader.err
}

func TestModelRequestLogging(t *testing.T) {
	const (
		entry = "gateway/team-a/public/listener/api"
		route = "team-a/coding/rule/0/match/0"
	)
	privateError := errors.New("private-upstream-error")
	for _, tt := range []struct {
		name      string
		operation string
		protocol  string
		port      string
		logLevel  slog.Level
		transport modelLogTransport
		want      modelLogRecord
	}{
		{
			name: "chat stream", operation: aidataplane.ModelChatCompletionsPath, port: "8080", logLevel: slog.LevelDebug,
			want: modelLogRecord{Level: "DEBUG", Code: 200, ListenerPort: 8080, Entry: entry, Route: route},
		},
		{
			name: "responses stream interrupted", operation: aidataplane.ModelResponsesPath, port: "8080", logLevel: slog.LevelInfo,
			transport: modelLogTransport{streamError: privateError},
			want: modelLogRecord{
				Level: "ERROR", Code: 200, ListenerPort: 8080, Entry: entry, Route: route,
				Interrupted: true, Reason: "RESPONSE_INTERRUPTED", Latency: 0.05,
			},
		},
		{
			name: "forward failure", operation: aidataplane.ModelChatCompletionsPath, port: "8080", logLevel: slog.LevelInfo,
			transport: modelLogTransport{forwardError: privateError},
			want:      modelLogRecord{Level: "ERROR", Code: 502, ListenerPort: 8080, Entry: entry, Reason: "MODEL_FORWARD_FAILED"},
		},
		{
			name: "invalid entry", operation: aidataplane.ModelChatCompletionsPath, port: "invalid", logLevel: slog.LevelDebug,
			want: modelLogRecord{Level: "DEBUG", Code: 400, Reason: "INVALID_MODEL_ENTRY"},
		},
		{
			name: "debug disabled", operation: aidataplane.ModelChatCompletionsPath, port: "8080", logLevel: slog.LevelInfo,
			want: modelLogRecord{Code: 200},
		},
		{
			name: "MCP on model path", operation: aidataplane.ModelChatCompletionsPath, protocol: "mcp", port: "invalid", logLevel: slog.LevelDebug,
			want: modelLogRecord{Code: 400},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var output bytes.Buffer
				logger := slog.New(slog.NewJSONHandler(&output, &slog.HandlerOptions{Level: tt.logLevel}))
				router := newModelLoggingServer(t, startModelLogLoader(t), logger, tt.transport)
				request := httptest.NewRequest(http.MethodPost, tt.operation+"?token=private-query", strings.NewReader(`{"model":"coding","private":"private-client-body"}`))
				request.Header.Set(aidataplane.ListenerPortHeader, tt.port)
				request.Header.Set(aidataplane.HostNameHeader, entry)
				request.Header.Set(aidataplane.EntryProtocolHeader, tt.protocol)
				request.Header.Set("Authorization", "Bearer private-client-key")
				response := httptest.NewRecorder()

				var interrupted any
				func() {
					defer func() { interrupted = recover() }()
					router.ServeHTTP(response, request)
				}()

				var wantPanic any
				if tt.want.Interrupted {
					wantPanic = http.ErrAbortHandler
				}

				if response.Code != tt.want.Code || interrupted != wantPanic {
					t.Fatalf("status/abort = %d/%v, want %d/%v", response.Code, interrupted, tt.want.Code, wantPanic)
				}

				if tt.want.Code == http.StatusOK && (!response.Flushed || response.Body.String() != "data: private-provider-event\n\n") {
					t.Errorf("stream flushed/body = %t/%q, want one unchanged event", response.Flushed, response.Body)
				}

				if tt.want.Level == "" {
					if output.Len() != 0 {
						t.Errorf("unexpected model log %q", &output)
					}

					return
				}

				if strings.Contains(output.String(), "private-") {
					t.Errorf("model log exposes request, response or upstream error data: %s", &output)
				}

				record := readModelLog(t, &output)
				want := tt.want
				want.Message = "model request"
				want.Operation = tt.operation
				if diff := cmp.Diff(want, record); diff != "" {
					t.Errorf("model request log mismatch (-want +got):\n%s", diff)
				}
			})
		})
	}
}

func readModelLog(t *testing.T, output io.Reader) modelLogRecord {
	t.Helper()
	decoder := json.NewDecoder(output)
	var record modelLogRecord
	if err := decoder.Decode(&record); err != nil {
		t.Fatalf("decode model request log: %v", err)
	}

	var extra json.RawMessage
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		t.Fatalf("model request log after first record = %s (%v), want EOF", extra, err)
	}

	return record
}

func startModelLogLoader(t *testing.T) *aiconfig.Loader {
	t.Helper()
	data, err := os.ReadFile("../../pkg/aidataplane/testdata/v1.json")
	if err != nil {
		t.Fatal(err)
	}

	config, err := aidataplane.Decode(data)
	if err != nil {
		t.Fatal(err)
	}

	source := configtest.New(t)
	source.Publish(t, *config)
	loader := aiconfig.NewLoader(source.Client, "test", slog.New(slog.NewTextHandler(io.Discard, nil)))
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- loader.Run(ctx) }()
	t.Cleanup(func() {
		cancel()
		if err := <-done; !errors.Is(err, context.Canceled) {
			t.Errorf("Run(stopped loader) error = %v, want context.Canceled", err)
		}
	})
	synctest.Wait()

	return loader
}

func newModelLoggingServer(
	t *testing.T,
	loader *aiconfig.Loader,
	logger *slog.Logger,
	transport modelLogTransport,
) http.Handler {
	t.Helper()
	client := &http.Client{Transport: transport}
	model, err := handler.NewModelProxy(modelproxy.New(loader, client), 1024, logger)
	if err != nil {
		t.Fatal(err)
	}

	mcp, err := handler.NewMCPProxy(mcpproxy.New(loader, client), 1024, logger)
	if err != nil {
		t.Fatal(err)
	}

	return New(testUnixListener(t), Handlers{ModelProxy: model, MCPProxy: mcp}, logger)
}
