package server

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/google/go-cmp/cmp"

	alsv1 "github.com/lgc202/ingate/api/als/v1"
	"github.com/lgc202/ingate/internal/aiproxy/handler"
	"github.com/lgc202/ingate/internal/aiproxy/service/mcpproxy"
	"github.com/lgc202/ingate/internal/pkg/accesslog"
	"github.com/lgc202/ingate/internal/pkg/aidataplane"
)

type mcpLogRecord struct {
	Level        string  `json:"level"`
	Message      string  `json:"msg"`
	Path         string  `json:"path"`
	ListenerPort int     `json:"listener_port"`
	Entry        string  `json:"entry"`
	Route        string  `json:"route"`
	Consumer     string  `json:"consumer"`
	MCPMethod    string  `json:"mcp_method"`
	MCPName      string  `json:"mcp_name"`
	Code         int     `json:"code"`
	Reason       string  `json:"reason"`
	Interrupted  bool    `json:"interrupted"`
	Latency      float64 `json:"latency"`
}

func TestMCPRequestLogging(t *testing.T) {
	const (
		entry      = "gateway/team-a/public/listener/api"
		route      = "team-a/tools"
		backend    = "team-a/tools-network"
		streamBody = "data: private-mcp-event\n\n"
	)
	privateError := errors.New("private-upstream-error")
	callToolBody := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"target-0__get_weather","arguments":{"secret":"private-arg"},"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28"}}}`
	for _, tt := range []struct {
		name      string
		method    string
		path      string
		port      string
		origin    string
		mcpMethod string
		mcpName   string
		body      string
		missingID bool
		logLevel  slog.Level
		transport modelLogTransport
		want      mcpLogRecord
		wantBack  string
	}{
		{
			name: "tools/call JSON success", method: http.MethodPost, path: "/mcp", port: "8080",
			mcpMethod: "tools/call", mcpName: "target-0__get_weather", body: callToolBody, logLevel: slog.LevelDebug,
			transport: modelLogTransport{contentType: "application/json", body: `{"jsonrpc":"2.0","id":1,"result":{"content":[{"type":"text","text":"private-result"}]}}`},
			want: mcpLogRecord{
				Level: "DEBUG", Code: 200, ListenerPort: 8080, Entry: entry, Route: route,
				MCPMethod: "tools/call", MCPName: "target-0__get_weather",
			},
			wantBack: backend,
		},
		{
			name: "SSE stream interrupted", method: http.MethodPost, path: "/mcp", port: "8080",
			mcpMethod: "tools/call", mcpName: "target-0__get_weather", body: callToolBody, logLevel: slog.LevelDebug,
			transport: modelLogTransport{contentType: "text/event-stream", body: streamBody, streamError: privateError},
			want: mcpLogRecord{
				Level: "ERROR", Code: 200, ListenerPort: 8080, Entry: entry, Route: route,
				MCPMethod: "tools/call", MCPName: "target-0__get_weather", Interrupted: true, Reason: "RESPONSE_INTERRUPTED", Latency: 0.05,
			},
			wantBack: backend,
		},
		{
			name: "forward failure", method: http.MethodPost, path: "/mcp", port: "8080",
			mcpMethod: "tools/call", mcpName: "target-0__get_weather", body: callToolBody, logLevel: slog.LevelInfo,
			transport: modelLogTransport{forwardError: privateError},
			want: mcpLogRecord{
				Level: "ERROR", Code: 502, ListenerPort: 8080, Entry: entry, Route: route,
				MCPMethod: "tools/call", MCPName: "target-0__get_weather", Reason: "MCP_FORWARD_FAILED",
			},
			wantBack: backend,
		},
		{
			name: "protocol header mismatch", method: http.MethodPost, path: "/mcp", port: "8080",
			mcpMethod: "tools/list", body: callToolBody, logLevel: slog.LevelDebug,
			want: mcpLogRecord{
				Level: "DEBUG", Code: 400, ListenerPort: 8080, Entry: entry, Route: route,
				Reason: "MCP_HEADER_MISMATCH",
			},
		},
		{
			name: "origin rejected", method: http.MethodPost, path: "/mcp", port: "8080",
			origin: "https://evil.example", mcpMethod: "tools/call", mcpName: "target-0__get_weather", body: callToolBody, logLevel: slog.LevelDebug,
			want: mcpLogRecord{
				Level: "DEBUG", Code: 403, ListenerPort: 8080, Entry: entry, Reason: "MCP_ORIGIN_FORBIDDEN",
			},
		},
		{
			name: "non-POST rejected", method: http.MethodGet, path: "/mcp", port: "8080", logLevel: slog.LevelDebug,
			want: mcpLogRecord{
				Level: "DEBUG", Code: 405, ListenerPort: 8080, Entry: entry, Reason: "MCP_METHOD_NOT_ALLOWED",
			},
		},
		{
			name: "invalid entry", method: http.MethodPost, path: "/mcp", port: "invalid",
			mcpMethod: "tools/call", mcpName: "target-0__get_weather", body: callToolBody, logLevel: slog.LevelDebug,
			want: mcpLogRecord{Level: "DEBUG", Code: 400, Reason: "INVALID_MCP_ENTRY"},
		},
		{
			name: "missing request identity", method: http.MethodPost, path: "/mcp", port: "8080",
			mcpMethod: "tools/call", mcpName: "target-0__get_weather", body: callToolBody, missingID: true, logLevel: slog.LevelInfo,
			transport: modelLogTransport{contentType: "application/json", body: `{"jsonrpc":"2.0","id":1,"result":{}}`},
			want:      mcpLogRecord{Code: 200},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var output bytes.Buffer
				reporter := new(testAccessLogReporter)
				logger := slog.New(slog.NewJSONHandler(&output, &slog.HandlerOptions{Level: tt.logLevel}))
				router := newModelLoggingServer(t, startModelLogLoader(t), logger, tt.transport, reporter)
				request := httptest.NewRequest(tt.method, tt.path+"?token=private-query", strings.NewReader(tt.body))
				request.Host = "gateway.example.com"
				request.Header.Set(aidataplane.ListenerPortHeader, tt.port)
				request.Header.Set(aidataplane.HostNameHeader, entry)
				request.Header.Set(aidataplane.EntryProtocolHeader, "mcp")
				request.Header.Set(aidataplane.EntrySchemeHeader, "https")
				request.Header.Set("Authorization", "Bearer private-client-key")
				request.Header.Set("Mcp-Protocol-Version", "2026-07-28")
				if tt.mcpMethod != "" {
					request.Header.Set("Mcp-Method", tt.mcpMethod)
				}

				if tt.mcpName != "" {
					request.Header.Set("Mcp-Name", tt.mcpName)
				}

				if tt.origin != "" {
					request.Header.Set("Origin", tt.origin)
				}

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

				if reporter.event != nil {
					t.Errorf("unexpected model event = %v", reporter.event)
				}

				wantMissing := 0
				if tt.missingID || tt.port != "8080" {
					wantMissing = 1
				}

				if reporter.missing != wantMissing {
					t.Errorf("missing identities = %d, want %d", reporter.missing, wantMissing)
				}

				event := reporter.mcpEvent
				if tt.port == "8080" && !tt.missingID {
					if event == nil || event.GetNamespace() != "team-a" || event.GetRouteName() != tt.want.Route ||
						event.GetBackendName() != tt.wantBack || event.GetMcpMethod() != tt.want.MCPMethod ||
						event.GetMcpName() != tt.want.MCPName || event.GetReason() != tt.want.Reason ||
						event.GetInterrupted() != tt.want.Interrupted || int(event.GetStatusCode()) != tt.want.Code ||
						event.GetRequestId() != request.Header.Get("X-Request-ID") ||
						event.GetStartTime().AsTime().Format(time.RFC3339Nano) != request.Header.Get(accesslog.StartTimeHeader) {
						t.Errorf("MCP access log = %v, want team-a route=%q backend=%q method=%q name=%q status=%d reason=%q",
							event, tt.want.Route, tt.wantBack, tt.want.MCPMethod, tt.want.MCPName, tt.want.Code, tt.want.Reason)
					}
				} else if event != nil {
					t.Errorf("MCP access log = %v, want no event", event)
				}

				if tt.want.Level == "" {
					if output.Len() != 0 {
						t.Errorf("unexpected MCP log %q", &output)
					}

					return
				}

				if strings.Contains(output.String(), "private-") {
					t.Errorf("MCP log exposes request, response or upstream error data: %s", &output)
				}

				record := readMCPLog(t, &output)
				want := tt.want
				want.Message = "mcp request"
				want.Path = tt.path
				if diff := cmp.Diff(want, record); diff != "" {
					t.Errorf("MCP request log mismatch (-want +got):\n%s", diff)
				}
			})
		})
	}
}

func TestMCPAccessLogTruncatesMethodAndName(t *testing.T) {
	method := strings.Repeat("m", accesslog.MaxMCPMethodRunes+1)
	name := strings.Repeat("工", accesslog.MaxMCPNameRunes+1)
	record := handler.MCPRequestLog{ResolvedRoute: mcpproxy.ResolvedRoute{
		MCPMethod: method, MCPName: name,
	}}
	event := new(alsv1.MCPLog)

	completeMCPAccessLog(event, record, false)

	if event.GetMcpMethod() != strings.Repeat("m", accesslog.MaxMCPMethodRunes) ||
		event.GetMcpName() != strings.Repeat("工", accesslog.MaxMCPNameRunes) {
		t.Error("MCP method and name sent to ALS were not truncated at configured limits")
	}
}

func readMCPLog(t *testing.T, output io.Reader) mcpLogRecord {
	t.Helper()
	decoder := json.NewDecoder(output)
	var record mcpLogRecord
	if err := decoder.Decode(&record); err != nil {
		t.Fatalf("decode MCP request log: %v", err)
	}

	var extra json.RawMessage
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		t.Fatalf("MCP request log after first record = %s (%v), want EOF", extra, err)
	}

	return record
}
