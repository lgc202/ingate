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
	"strconv"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/google/go-cmp/cmp"

	alsv1 "github.com/lgc202/ingate/api/als/v1"
	"github.com/lgc202/ingate/internal/aiproxy/handler"
	"github.com/lgc202/ingate/internal/aiproxy/pkg/aiconfig"
	"github.com/lgc202/ingate/internal/aiproxy/pkg/configtest"
	"github.com/lgc202/ingate/internal/aiproxy/service/mcpproxy"
	"github.com/lgc202/ingate/internal/aiproxy/service/modelproxy"
	"github.com/lgc202/ingate/internal/pkg/accesslog"
	"github.com/lgc202/ingate/internal/pkg/aidataplane"
)

type modelLogTransport struct {
	forwardError error
	streamError  error
	contentType  string
	body         string
}

type modelLogReadError struct {
	err error
}

type testAccessLogReporter struct {
	event    *alsv1.ModelLog
	mcpEvent *alsv1.MCPLog
	missing  int
}

type modelLogRecord struct {
	Level        string          `json:"level"`
	Message      string          `json:"msg"`
	Operation    string          `json:"operation"`
	ListenerPort int             `json:"listener_port"`
	Entry        string          `json:"entry"`
	Route        string          `json:"route"`
	Consumer     string          `json:"consumer"`
	Code         int             `json:"code"`
	Reason       string          `json:"reason"`
	Interrupted  bool            `json:"interrupted"`
	Latency      float64         `json:"latency"`
	InputTokens  json.RawMessage `json:"input_tokens"`
	OutputTokens json.RawMessage `json:"output_tokens"`
}

func (transport modelLogTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	_ = request.Body.Close()
	if transport.forwardError != nil {
		return nil, transport.forwardError
	}

	var body io.Reader = strings.NewReader(transport.body)
	length := int64(len(transport.body))
	if transport.streamError != nil {
		body = io.MultiReader(body, modelLogReadError{err: transport.streamError})
		length = -1
	}

	return &http.Response{
		StatusCode:    http.StatusOK,
		Header:        http.Header{"Content-Type": {transport.contentType}},
		Body:          io.NopCloser(body),
		ContentLength: length,
	}, nil
}

func (reader modelLogReadError) Read([]byte) (int, error) {
	time.Sleep(50 * time.Millisecond)

	return 0, reader.err
}

func (*testAccessLogReporter) Begin() bool { return true }

func (*testAccessLogReporter) End() {}

func (r *testAccessLogReporter) Enqueue(event *alsv1.ModelLog) {
	r.event = event
}

func (r *testAccessLogReporter) EnqueueMCP(event *alsv1.MCPLog) {
	r.mcpEvent = event
}

func (r *testAccessLogReporter) SkipMissingIdentity() {
	r.missing++
}

func TestModelRequestLogging(t *testing.T) {
	const (
		entry  = "gateway/team-a/public/listener/api"
		route  = "team-a/coding/rule/0/match/0"
		stream = "data: private-provider-event\n\n"
	)
	privateError := errors.New("private-upstream-error")
	for _, tt := range []struct {
		name      string
		operation string
		protocol  string
		encoding  string
		port      string
		missingID bool
		logLevel  slog.Level
		transport modelLogTransport
		want      modelLogRecord
	}{
		{
			name: "chat JSON with usage", operation: aidataplane.ModelChatCompletionsPath, port: "8080", logLevel: slog.LevelDebug,
			transport: modelLogTransport{
				contentType: "application/json",
				body:        `{"private":"private-provider-content","usage":{"prompt_tokens":120,"completion_tokens":0}}`,
			},
			want: modelLogRecord{
				Level: "DEBUG", Code: 200, ListenerPort: 8080, Entry: entry, Route: route,
				InputTokens: json.RawMessage("120"), OutputTokens: json.RawMessage("0"),
			},
		},
		{
			name: "responses SSE with usage", operation: aidataplane.ModelResponsesPath, port: "8080", logLevel: slog.LevelDebug,
			transport: modelLogTransport{
				contentType: "text/event-stream",
				body: "event: response.completed\n" +
					"data: {\"type\":\"response.completed\",\"response\":{\"usage\":{\"input_tokens\":11,\"output_tokens\":7}}}\n\n",
			},
			want: modelLogRecord{
				Level: "DEBUG", Code: 200, ListenerPort: 8080, Entry: entry, Route: route,
				InputTokens: json.RawMessage("11"), OutputTokens: json.RawMessage("7"),
			},
		},
		{
			name: "responses stream interrupted", operation: aidataplane.ModelResponsesPath, port: "8080", logLevel: slog.LevelDebug,
			transport: modelLogTransport{
				contentType: "text/event-stream", streamError: privateError,
				body: stream + "data: {\"type\":\"response.completed\",\"response\":{\"usage\":{\"input_tokens\":11,\"output_tokens\":7}}}\n",
			},
			want: modelLogRecord{
				Level: "ERROR", Code: 200, ListenerPort: 8080, Entry: entry, Route: route,
				Interrupted: true, Reason: "RESPONSE_INTERRUPTED", Latency: 0.05,
			},
		},
		{
			name: "forward failure", operation: aidataplane.ModelChatCompletionsPath, port: "8080", logLevel: slog.LevelInfo,
			transport: modelLogTransport{forwardError: privateError},
			want:      modelLogRecord{Level: "ERROR", Code: 502, ListenerPort: 8080, Entry: entry, Route: route, Reason: "MODEL_FORWARD_FAILED"},
		},
		{
			name: "unsupported request encoding", operation: aidataplane.ModelChatCompletionsPath,
			port: "8080", encoding: "gzip", logLevel: slog.LevelDebug,
			want: modelLogRecord{Level: "DEBUG", Code: 415, ListenerPort: 8080, Entry: entry, Reason: "MODEL_ENCODING_UNSUPPORTED"},
		},
		{
			name: "invalid entry", operation: aidataplane.ModelChatCompletionsPath, port: "invalid", logLevel: slog.LevelDebug,
			want: modelLogRecord{Level: "DEBUG", Code: 400, Reason: "INVALID_MODEL_ENTRY"},
		},
		{
			name: "usage reported with debug disabled", operation: aidataplane.ModelChatCompletionsPath, port: "8080", logLevel: slog.LevelInfo,
			transport: modelLogTransport{contentType: "application/json", body: `{"usage":{"prompt_tokens":120,"completion_tokens":0}}`},
			want:      modelLogRecord{Code: 200, Route: route, InputTokens: json.RawMessage("120"), OutputTokens: json.RawMessage("0")},
		},
		{
			name: "missing request identity", operation: aidataplane.ModelChatCompletionsPath, port: "8080", logLevel: slog.LevelInfo,
			missingID: true,
			transport: modelLogTransport{contentType: "application/json", body: `{}`},
			want:      modelLogRecord{Code: 200},
		},
		{
			name: "MCP on model path", operation: aidataplane.ModelChatCompletionsPath, protocol: "mcp", port: "invalid", logLevel: slog.LevelInfo,
			want: modelLogRecord{Code: 400},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var output bytes.Buffer
				reporter := new(testAccessLogReporter)
				logger := slog.New(slog.NewJSONHandler(&output, &slog.HandlerOptions{Level: tt.logLevel}))
				router := newModelLoggingServer(t, startModelLogLoader(t), logger, tt.transport, reporter)
				request := httptest.NewRequest(http.MethodPost, tt.operation+"?token=private-query", strings.NewReader(`{"model":"coding","private":"private-client-body"}`))
				request.Header.Set(aidataplane.ListenerPortHeader, tt.port)
				request.Header.Set(aidataplane.HostNameHeader, entry)
				protocol := tt.protocol
				if protocol == "" {
					protocol = "model"
				}

				request.Header.Set(aidataplane.EntryProtocolHeader, protocol)
				request.Header.Set("Authorization", "Bearer private-client-key")
				request.Header.Set("Content-Encoding", tt.encoding)
				request.Header.Set(accesslog.StartTimeHeader, "2026-12-06T06:00:00Z")
				if !tt.missingID {
					request.Header.Set("X-Request-ID", "550e8400-e29b-41d4-a716-446655440000")
				}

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

				event := reporter.event
				wantMissing := 0
				if tt.missingID || tt.port != "8080" {
					wantMissing = 1
				}

				if reporter.missing != wantMissing {
					t.Errorf("missing identities = %d, want %d", reporter.missing, wantMissing)
				}

				if tt.port == "8080" && tt.protocol != "mcp" && !tt.missingID {
					if event == nil || event.GetNamespace() != "team-a" || event.GetRouteName() != tt.want.Route ||
						event.GetReason() != tt.want.Reason || event.GetInterrupted() != tt.want.Interrupted ||
						event.GetRequestId() != request.Header.Get("X-Request-ID") ||
						event.GetStartTime().AsTime().Format(time.RFC3339Nano) != request.Header.Get(accesslog.StartTimeHeader) {
						t.Errorf("access log = %v, want team-a, route %q and reason %q", event, tt.want.Route, tt.want.Reason)
					}

					if tt.want.InputTokens != nil && (event == nil || event.InputTokens == nil || event.OutputTokens == nil ||
						strconv.FormatUint(event.GetInputTokens(), 10) != string(tt.want.InputTokens) ||
						strconv.FormatUint(event.GetOutputTokens(), 10) != string(tt.want.OutputTokens)) {
						t.Errorf("ALS usage = %v, want input %s, output %s", event, tt.want.InputTokens, tt.want.OutputTokens)
					}

					if tt.want.Route != "" && (event.GetRequestedModel() != "coding" || event.GetUpstreamModel() != "code-v2") {
						t.Errorf("access log models = %q/%q, want coding/code-v2", event.GetRequestedModel(), event.GetUpstreamModel())
					}
				} else if event != nil {
					t.Errorf("access log = %v, want no model event", event)
				}

				if tt.want.Code == http.StatusOK {
					wantFlush := tt.transport.contentType == "text/event-stream"
					if response.Flushed != wantFlush || response.Body.String() != tt.transport.body {
						t.Errorf("response flushed/body = %t/%q, want %t/%q", response.Flushed, response.Body, wantFlush, tt.transport.body)
					}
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
				if want.InputTokens == nil {
					want.InputTokens = json.RawMessage("null")
					want.OutputTokens = json.RawMessage("null")
				}

				if diff := cmp.Diff(want, record); diff != "" {
					t.Errorf("model request log mismatch (-want +got):\n%s", diff)
				}
			})
		})
	}
}

func TestModelAccessLogTruncatesModelNames(t *testing.T) {
	name := strings.Repeat("模", accesslog.MaxModelNameRunes+1)
	record := handler.ModelRequestLog{ResolvedRoute: modelproxy.ResolvedRoute{
		RequestedModel: name, UpstreamModel: name,
	}}
	event := new(alsv1.ModelLog)

	completeModelAccessLog(event, record, false)

	want := strings.Repeat("模", accesslog.MaxModelNameRunes)
	if event.RequestedModel != want || event.UpstreamModel != want {
		t.Error("model names sent to ALS were not truncated at the configured character limit")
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
	config := configtest.LoadFixture(t, "../../pkg/aidataplane/testdata/v1.json")

	source := configtest.New(t)
	source.Publish(t, *config)

	return startServerTestLoader(t, source)
}

func startServerTestLoader(t *testing.T, source *configtest.Source) *aiconfig.Loader {
	t.Helper()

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
	transport http.RoundTripper,
	report AccessLogReporter,
) http.Handler {
	t.Helper()
	client := &http.Client{Transport: transport}
	model := handler.NewModelProxy(modelproxy.New(loader, client), 1024, logger)
	mcp := handler.NewMCPProxy(mcpproxy.New(loader, client, logger), 1024, logger)

	return New(testUnixListener(t), Handlers{ModelProxy: model, MCPProxy: mcp, AccessLogs: report}, logger)
}
