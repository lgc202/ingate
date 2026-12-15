package mcp

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/google/go-cmp/cmp"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/durationpb"

	"github.com/lgc202/ingate/internal/aiproxy/ratelimit"
	"github.com/lgc202/ingate/internal/aiproxy/xds"
	"github.com/lgc202/ingate/internal/aiproxy/xds/xdstest"
	"github.com/lgc202/ingate/internal/pkg/accesslog"
	"github.com/lgc202/ingate/internal/pkg/aidataplane"
	aidataplanev1 "github.com/lgc202/ingate/internal/pkg/rpc/gen/aidataplane/v1"
	alsv1 "github.com/lgc202/ingate/internal/pkg/rpc/gen/als/v1"
	policyv1 "github.com/lgc202/ingate/internal/pkg/rpc/gen/policy/v1"
)

const (
	testEntryHost = "gateway/team-a/public/listener/api"
	callToolBody  = `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"target-0__get_weather","arguments":{"secret":"private-arg"},"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28"}}}`
)

type roundTripFunc func(*http.Request) (*http.Response, error)

type logTransport struct {
	forwardError error
	streamError  error
	contentType  string
	body         string
}

type delayedReadError struct {
	err error
}

type fakeAccessLogReporter struct {
	event   *alsv1.MCPLog
	missing int
}

type fakeRateLimitService struct {
	calls []*policyv1.CheckLimitsRequest
	reply *policyv1.CheckLimitsReply
	err   error
}

func (f *fakeRateLimitService) CheckLimits(_ context.Context, req *policyv1.CheckLimitsRequest, _ ...grpc.CallOption) (*policyv1.CheckLimitsReply, error) {
	f.calls = append(f.calls, req)
	if f.err != nil {
		return nil, f.err
	}

	return f.reply, nil
}

func (f *fakeRateLimitService) RecordTokens(_ context.Context, _ *policyv1.RecordTokensRequest, _ ...grpc.CallOption) (*policyv1.RecordTokensReply, error) {
	return &policyv1.RecordTokensReply{}, nil
}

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

func TestSameOrigin(t *testing.T) {
	for _, tt := range []struct {
		name, host, scheme string
		origins            []string
		want               bool
	}{
		{name: "absent", host: "example.com", want: true},
		{name: "same", host: "example.com", origins: []string{"http://example.com"}, want: true},
		{name: "default port", host: "example.com:80", origins: []string{"http://example.com"}, want: true},
		{name: "default port origin", host: "example.com", origins: []string{"http://example.com:80"}, want: true},
		{name: "case", host: "Example.COM", origins: []string{"http://example.com"}, want: true},
		{name: "ipv6", host: "[::1]:80", origins: []string{"http://[::1]"}, want: true},
		{name: "ipv6 canonical", host: "[0:0:0:0:0:0:0:1]", origins: []string{"http://[::1]:80"}, want: true},
		{name: "cross host", host: "example.com", origins: []string{"http://evil.example"}},
		{name: "cross scheme", host: "example.com", origins: []string{"https://example.com"}},
		{name: "HTTPS default port", host: "example.com:443", scheme: "https", origins: []string{"https://example.com"}, want: true},
		{name: "HTTPS rejects HTTP origin", host: "example.com", scheme: "https", origins: []string{"http://example.com"}},
		{name: "cross port", host: "example.com:8080", origins: []string{"http://example.com"}},
		{name: "null", host: "example.com", origins: []string{"null"}},
		{name: "empty", host: "example.com", origins: []string{""}},
		{name: "duplicate", host: "example.com", origins: []string{"http://example.com", "http://example.com"}},
		{name: "multiple", host: "example.com", origins: []string{"http://example.com http://evil.example"}},
		{name: "userinfo", host: "example.com", origins: []string{"http://user@example.com"}},
		{name: "path", host: "example.com", origins: []string{"http://example.com/"}},
		{name: "empty fragment", host: "example.com", origins: []string{"http://example.com#"}},
		{name: "empty query", host: "example.com", origins: []string{"http://example.com?"}},
		{name: "invalid host", host: "example.com:", origins: []string{"http://example.com:"}},
		{name: "invalid port", host: "example.com:99999", origins: []string{"http://example.com:99999"}},
		{name: "unbracketed ipv6", host: "::1", origins: []string{"http://[::1]"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodPost, "http://example.com/mcp", nil)
			request.Host = tt.host
			if tt.origins != nil {
				request.Header["Origin"] = tt.origins
			}

			request.Header.Set("Forwarded", "proto=https;host=evil.example")
			request.Header.Set("Sec-Fetch-Site", "same-origin")
			request.Header.Set(aidataplane.EntrySchemeHeader, tt.scheme)

			if got := sameOrigin(request); got != tt.want {
				t.Errorf("sameOrigin(%q, %v) = %t, want %t", tt.host, tt.origins, got, tt.want)
			}
		})
	}
}

func TestProxyForwardsToolCallAndScrubsHeaders(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		called := false
		transport := roundTripFunc(func(r *http.Request) (*http.Response, error) {
			called = true
			body, err := io.ReadAll(r.Body)
			if err != nil {
				t.Errorf("ReadAll(outbound body) error = %v", err)
			}

			if r.Method != http.MethodPost || r.URL.EscapedPath() != "/stream" || r.URL.RawQuery != "" {
				t.Errorf("outbound = %s %s, want POST /stream", r.Method, r.URL)
			}

			if r.Header.Get(aidataplane.TargetHeader) == "" || r.Header.Get(aidataplane.TargetHeader) == "spoofed" {
				t.Errorf("target = %q, want generated target", r.Header.Get(aidataplane.TargetHeader))
			}

			if r.Header.Get("Mcp-Protocol-Version") != Version || r.Header.Get("Origin") != "http://example.com" || r.Header.Get("Mcp-Name") != "get_weather" {
				t.Errorf("forwarded MCP headers = %v", r.Header)
			}

			for _, private := range []string{"Authorization", "Cookie", "Connection", "X-Private-Hop", "X-Ingate-Test", aidataplane.ListenerPortHeader, aidataplane.HostNameHeader} {
				if r.Header.Get(private) != "" {
					t.Errorf("retained private header %q", private)
				}
			}

			return &http.Response{
				StatusCode:    http.StatusOK,
				Header:        http.Header{"Content-Type": {"application/json"}},
				Body:          io.NopCloser(strings.NewReader(string(body))),
				ContentLength: int64(len(body)),
			}, nil
		})
		proxy, _ := newTestProxy(t, transport, 1024, nil, fixtureConfig(t))
		request := newTrustedMCPRequest(http.MethodPost, "/mcp", callToolBody)
		request.Header.Set("Mcp-Method", "tools/call")
		request.Header.Set("Mcp-Name", "target-0__get_weather")
		request.Header.Set("Origin", "http://example.com")
		request.Header.Set("Authorization", "private credential")
		request.Header.Set("Cookie", "private cookie")
		request.Header.Set("Connection", "keep-alive, X-Private-Hop")
		request.Header.Set("X-Private-Hop", "private")
		request.Header.Set("X-Ingate-Test", "private")
		request.Header.Set(aidataplane.TargetHeader, "spoofed")
		response := httptest.NewRecorder()

		proxy.ServeHTTP(response, request)

		if !called || response.Code != http.StatusOK || !strings.Contains(response.Body.String(), `"name":"get_weather"`) {
			t.Errorf("ServeHTTP() = (called %t, status %d, body %s)", called, response.Code, response.Body)
		}
	})
}

func TestProxyRejectsInvalidHTTPAndMetadata(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		proxy, _ := newTestProxy(t, rejectUnexpectedRequest(t), 1024, nil, fixtureConfig(t))

		// 非 POST -> 405 + Allow: POST。
		rec := httptest.NewRecorder()
		proxy.ServeHTTP(rec, newTrustedMCPRequest(http.MethodDelete, "/mcp", ""))
		if rec.Code != http.StatusMethodNotAllowed || rec.Header().Get("Allow") != http.MethodPost {
			t.Errorf("DELETE status/allow = %d/%q, want 405/POST", rec.Code, rec.Header().Get("Allow"))
		}

		// 跨源 / 不透明源 -> 403。
		for _, origin := range []string{"http://evil.example", "null"} {
			req := newTrustedMCPRequest(http.MethodPost, "/mcp", callToolBody)
			req.Header.Set("Origin", origin)
			rec = httptest.NewRecorder()
			proxy.ServeHTTP(rec, req)
			if rec.Code != http.StatusForbidden {
				t.Errorf("origin(%q) status = %d, want 403", origin, rec.Code)
			}
		}

		// 精确路径不匹配 -> 404。
		for _, path := range []string{"/mcpx", "/mcp/"} {
			rec = httptest.NewRecorder()
			proxy.ServeHTTP(rec, newTrustedMCPRequest(http.MethodPost, path, callToolBody))
			if rec.Code != http.StatusNotFound {
				t.Errorf("path(%q) status = %d, want 404", path, rec.Code)
			}
		}

		// 镜像头与协议版本错误保留原始 ID 与 JSON-RPC 错误码。
		const body = `{"jsonrpc":"2.0","id":9007199254740993,"method":"tools/list","params":{"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28"}}}`
		for _, tt := range []struct {
			name   string
			change func(http.Header)
			code   int
		}{
			{name: "missing version", change: func(h http.Header) { h.Del("MCP-Protocol-Version") }, code: codeHeaderMismatch},
			{name: "duplicate version", change: func(h http.Header) { h.Add("MCP-Protocol-Version", Version) }, code: codeHeaderMismatch},
			{name: "unsupported version", change: func(h http.Header) { h.Set("MCP-Protocol-Version", "2025-11-25") }, code: codeUnsupportedProtocolVersion},
			{name: "method mismatch", change: func(h http.Header) { h.Set("Mcp-Method", "tools/call") }, code: codeHeaderMismatch},
		} {
			req := newTrustedMCPRequest(http.MethodPost, "/mcp", body)
			tt.change(req.Header)
			rec = httptest.NewRecorder()
			proxy.ServeHTTP(rec, req)

			var result struct {
				JSONRPC string          `json:"jsonrpc"`
				ID      json.RawMessage `json:"id"`
				Error   struct {
					Code int                        `json:"code"`
					Data map[string]json.RawMessage `json:"data"`
				} `json:"error"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &result); err != nil {
				t.Fatal(err)
			}

			if rec.Code != http.StatusBadRequest || result.JSONRPC != "2.0" || string(result.ID) != "9007199254740993" || result.Error.Code != tt.code {
				t.Errorf("%s: status=%d body=%s", tt.name, rec.Code, rec.Body)
			}

			if tt.code == codeUnsupportedProtocolVersion && (string(result.Error.Data["requested"]) != `"2025-11-25"` || string(result.Error.Data["supported"]) != `["2026-07-28"]`) {
				t.Errorf("unsupported version data = %v", result.Error.Data)
			}
		}
	})
}

func TestProxyScopesCatalogAndCallsByConsumer(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		config := fixtureConfig(t)
		proxy, source := newTestProxy(t, rejectUnexpectedRequest(t), 1024, nil, config)
		resources := xdstest.Resources(t, *config)
		for _, resource := range resources {
			if route := resource.GetMcpRoute(); route != nil {
				route.RequireConsumerAuth = true
				route.Grants = []*aidataplanev1.MCPRouteGrant{
					{ConsumerName: "catalog-reader", Tools: []string{"target-0__search"}},
					{ConsumerName: "document-reader", Tools: []string{"target-0__read"}},
					{ConsumerName: "whole-route"},
				}
			}
		}

		for _, consumer := range []string{"catalog-reader", "document-reader", "whole-route"} {
			resources = append(resources, &aidataplanev1.Resource{
				Name: "consumer-key/team-a/" + consumer,
				Payload: &aidataplanev1.Resource_ConsumerKey{ConsumerKey: &aidataplanev1.ConsumerKey{
					Namespace:    "team-a",
					Name:         consumer,
					ConsumerName: consumer,
					KeyHash:      fmt.Sprintf("%x", sha256.Sum256([]byte(consumer+"-token"))),
				}},
			})
		}

		source.PublishResources(t, resources)
		synctest.Wait()

		calls := 0
		proxy.client.Transport = roundTripFunc(func(request *http.Request) (*http.Response, error) {
			calls++
			if request.Header.Get("Authorization") != "" {
				t.Error("consumer key reached the upstream")
			}

			body, err := io.ReadAll(request.Body)
			if err != nil {
				return nil, err
			}

			var rpc struct {
				ID json.RawMessage `json:"id"`
			}
			if err := json.Unmarshal(body, &rpc); err != nil {
				return nil, err
			}

			result := `{"tools":[{"name":"search"}],"nextCursor":"opaque","ttlMs":30000,"cacheScope":"public"}`
			if request.Header.Get("Mcp-Method") == "tools/call" {
				result = `{"content":[{"type":"text","text":"ok"}]}`
			} else if strings.Contains(string(body), `"cursor":"opaque"`) {
				result = `{"tools":[{"name":"read"}]}`
			}

			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": {"application/json"}, "Cache-Control": {"public"}},
				Body:       io.NopCloser(strings.NewReader(`{"jsonrpc":"2.0","id":` + string(rpc.ID) + `,"result":` + result + `}`)),
			}, nil
		})

		const listBody = `{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28"}}}`
		const searchCallBody = `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"target-0__search","_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28"}}}`
		for _, tt := range []struct {
			consumer, method, name, body string
			tools                        []string
			wantStatus                   int
			wantCalls                    int
		}{
			{consumer: "catalog-reader", method: "server/discover", body: `{"jsonrpc":"2.0","id":1,"method":"server/discover","params":{"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28"}}}`, wantStatus: http.StatusOK},
			{consumer: "whole-route", method: "prompts/list", body: `{"jsonrpc":"2.0","id":1,"method":"prompts/list","params":{"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28"}}}`, wantStatus: http.StatusOK},
			{consumer: "catalog-reader", method: "tools/list", body: listBody, tools: []string{"target-0__search"}, wantStatus: http.StatusOK, wantCalls: 2},
			{consumer: "document-reader", method: "tools/list", body: listBody, tools: []string{"target-0__read"}, wantStatus: http.StatusOK, wantCalls: 2},
			{consumer: "whole-route", method: "tools/list", body: listBody, tools: []string{"target-0__search", "target-0__read"}, wantStatus: http.StatusOK, wantCalls: 2},
			{consumer: "catalog-reader", method: "tools/call", name: "target-0__search", body: searchCallBody, wantStatus: http.StatusOK, wantCalls: 1},
			{consumer: "document-reader", method: "tools/call", name: "target-0__search", body: searchCallBody, wantStatus: http.StatusForbidden},
		} {
			before := calls
			req := newTrustedMCPRequest(http.MethodPost, "/mcp", tt.body)
			req.Header.Set("Mcp-Method", tt.method)
			req.Header.Del("Mcp-Name")
			if tt.name != "" {
				req.Header.Set("Mcp-Name", tt.name)
			}

			req.Header.Set("Authorization", "Bearer "+tt.consumer+"-token")
			rec := httptest.NewRecorder()
			proxy.ServeHTTP(rec, req)

			if rec.Code != tt.wantStatus || calls-before != tt.wantCalls {
				t.Errorf("%s %s: status=%d calls=%d, want %d/%d", tt.consumer, tt.method, rec.Code, calls-before, tt.wantStatus, tt.wantCalls)
			}

			if tt.method == "tools/list" {
				var catalog struct {
					Result struct {
						Tools []struct{ Name string }
					}
				}
				if err := json.Unmarshal(rec.Body.Bytes(), &catalog); err != nil {
					t.Fatal(err)
				}

				var names []string
				for _, tool := range catalog.Result.Tools {
					names = append(names, tool.Name)
				}

				if !slices.Equal(names, tt.tools) || rec.Header().Get("Cache-Control") != "private, no-store" {
					t.Errorf("catalog(%s) = %v (%q), want %v private", tt.consumer, names, rec.Header().Get("Cache-Control"), tt.tools)
				}
			}
		}
	})
}

func TestMCPRequestLoggingAndALSReporting(t *testing.T) {
	const (
		route      = "team-a/tools"
		backend    = "team-a/tools-network"
		streamBody = "data: private-mcp-event\n\n"
	)
	privateError := errors.New("private-upstream-error")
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
		transport logTransport
		want      mcpLogRecord
		wantBack  string
	}{
		{
			name: "tools/call JSON success", method: http.MethodPost, path: "/mcp", port: "8080",
			mcpMethod: "tools/call", mcpName: "target-0__get_weather", body: callToolBody, logLevel: slog.LevelDebug,
			transport: logTransport{contentType: "application/json", body: `{"jsonrpc":"2.0","id":1,"result":{"content":[{"type":"text","text":"private-result"}]}}`},
			want:      mcpLogRecord{Level: "DEBUG", Code: 200, ListenerPort: 8080, Entry: testEntryHost, Route: route, MCPMethod: "tools/call", MCPName: "target-0__get_weather"},
			wantBack:  backend,
		},
		{
			name: "SSE stream interrupted", method: http.MethodPost, path: "/mcp", port: "8080",
			mcpMethod: "tools/call", mcpName: "target-0__get_weather", body: callToolBody, logLevel: slog.LevelDebug,
			transport: logTransport{contentType: "text/event-stream", body: streamBody, streamError: privateError},
			want:      mcpLogRecord{Level: "ERROR", Code: 200, ListenerPort: 8080, Entry: testEntryHost, Route: route, MCPMethod: "tools/call", MCPName: "target-0__get_weather", Interrupted: true, Reason: "RESPONSE_INTERRUPTED", Latency: 0.05},
			wantBack:  backend,
		},
		{
			name: "forward failure", method: http.MethodPost, path: "/mcp", port: "8080",
			mcpMethod: "tools/call", mcpName: "target-0__get_weather", body: callToolBody, logLevel: slog.LevelInfo,
			transport: logTransport{forwardError: privateError},
			want:      mcpLogRecord{Level: "ERROR", Code: 502, ListenerPort: 8080, Entry: testEntryHost, Route: route, MCPMethod: "tools/call", MCPName: "target-0__get_weather", Reason: "MCP_FORWARD_FAILED"},
			wantBack:  backend,
		},
		{
			name: "protocol header mismatch", method: http.MethodPost, path: "/mcp", port: "8080",
			mcpMethod: "tools/list", body: callToolBody, logLevel: slog.LevelDebug,
			want: mcpLogRecord{Level: "DEBUG", Code: 400, ListenerPort: 8080, Entry: testEntryHost, Route: route, Reason: "MCP_HEADER_MISMATCH"},
		},
		{
			name: "origin rejected", method: http.MethodPost, path: "/mcp", port: "8080",
			origin: "https://evil.example", mcpMethod: "tools/call", mcpName: "target-0__get_weather", body: callToolBody, logLevel: slog.LevelDebug,
			want: mcpLogRecord{Level: "DEBUG", Code: 403, ListenerPort: 8080, Entry: testEntryHost, Reason: "MCP_ORIGIN_FORBIDDEN"},
		},
		{
			name: "non-POST rejected", method: http.MethodGet, path: "/mcp", port: "8080", logLevel: slog.LevelDebug,
			want: mcpLogRecord{Level: "DEBUG", Code: 405, ListenerPort: 8080, Entry: testEntryHost, Reason: "MCP_METHOD_NOT_ALLOWED"},
		},
		{
			name: "invalid entry", method: http.MethodPost, path: "/mcp", port: "invalid",
			mcpMethod: "tools/call", mcpName: "target-0__get_weather", body: callToolBody, logLevel: slog.LevelDebug,
			want: mcpLogRecord{Level: "DEBUG", Code: 400, Reason: "INVALID_MCP_ENTRY"},
		},
		{
			name: "missing request identity", method: http.MethodPost, path: "/mcp", port: "8080",
			mcpMethod: "tools/call", mcpName: "target-0__get_weather", body: callToolBody, missingID: true, logLevel: slog.LevelInfo,
			transport: logTransport{contentType: "application/json", body: `{"jsonrpc":"2.0","id":1,"result":{}}`},
			want:      mcpLogRecord{Code: 200},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var output bytes.Buffer
				reporter := new(fakeAccessLogReporter)
				logger := slog.New(slog.NewJSONHandler(&output, &slog.HandlerOptions{Level: tt.logLevel}))
				proxy, _ := newTestProxyWithLogger(t, tt.transport, 1024, logger, reporter, fixtureConfig(t))

				request := httptest.NewRequest(tt.method, tt.path+"?token=private-query", strings.NewReader(tt.body))
				request.Host = "gateway.example.com"
				request.Header.Set(aidataplane.ListenerPortHeader, tt.port)
				request.Header.Set(aidataplane.HostNameHeader, testEntryHost)
				request.Header.Set(aidataplane.EntrySchemeHeader, "https")
				request.Header.Set("Authorization", "Bearer private-client-key")
				request.Header.Set("Mcp-Protocol-Version", Version)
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
					proxy.ServeHTTP(response, request)
				}()

				var wantPanic any
				if tt.want.Interrupted {
					wantPanic = http.ErrAbortHandler
				}

				if response.Code != tt.want.Code || interrupted != wantPanic {
					t.Fatalf("status/abort = %d/%v, want %d/%v", response.Code, interrupted, tt.want.Code, wantPanic)
				}

				wantMissing := 0
				if tt.missingID || tt.port != "8080" {
					wantMissing = 1
				}

				if reporter.missing != wantMissing {
					t.Errorf("missing identities = %d, want %d", reporter.missing, wantMissing)
				}

				event := reporter.event
				if tt.port == "8080" && !tt.missingID {
					if event == nil || event.GetNamespace() != "team-a" || event.GetRouteName() != tt.want.Route ||
						event.GetBackendName() != tt.wantBack || event.GetMcpMethod() != tt.want.MCPMethod ||
						event.GetMcpName() != tt.want.MCPName || event.GetReason() != tt.want.Reason ||
						event.GetInterrupted() != tt.want.Interrupted || int(event.GetStatusCode()) != tt.want.Code {
						t.Errorf("MCP access log = %v, want route=%q backend=%q method=%q name=%q status=%d reason=%q",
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
					t.Errorf("MCP log exposes private data: %s", &output)
				}

				var record mcpLogRecord
				if err := json.NewDecoder(&output).Decode(&record); err != nil {
					t.Fatalf("decode MCP log: %v", err)
				}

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
	synctest.Test(t, func(t *testing.T) {
		longMethod := strings.Repeat("m", accesslog.MaxMCPMethodRunes+1)
		reporter := new(fakeAccessLogReporter)
		proxy, _ := newTestProxy(t, rejectUnexpectedRequest(t), 4096, reporter, fixtureConfig(t))

		body := `{"jsonrpc":"2.0","id":1,"method":"` + longMethod + `","params":{"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28"}}}`
		req := newTrustedMCPRequest(http.MethodPost, "/mcp", body)
		req.Header.Set("Mcp-Method", longMethod)
		req.Header.Set("X-Request-ID", "550e8400-e29b-41d4-a716-446655440000")
		req.Header.Set(accesslog.StartTimeHeader, "2026-12-06T06:00:00Z")
		rec := httptest.NewRecorder()
		proxy.ServeHTTP(rec, req)

		wantMethod := strings.Repeat("m", accesslog.MaxMCPMethodRunes)
		if reporter.event == nil || reporter.event.GetMcpMethod() != wantMethod {
			t.Errorf("ALS MCP method = %v, want truncated to %d runes", reporter.event, accesslog.MaxMCPMethodRunes)
		}
	})
}

func (f roundTripFunc) RoundTrip(request *http.Request) (*http.Response, error) {
	defer func() { _ = request.Body.Close() }()

	return f(request)
}

func (t logTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	_ = request.Body.Close()
	if t.forwardError != nil {
		return nil, t.forwardError
	}

	var body io.Reader = strings.NewReader(t.body)
	length := int64(len(t.body))
	if t.streamError != nil {
		body = io.MultiReader(body, delayedReadError{err: t.streamError})
		length = -1
	}

	return &http.Response{
		StatusCode:    http.StatusOK,
		Header:        http.Header{"Content-Type": {t.contentType}},
		Body:          io.NopCloser(body),
		ContentLength: length,
	}, nil
}

func (r delayedReadError) Read([]byte) (int, error) {
	time.Sleep(50 * time.Millisecond)

	return 0, r.err
}

func (r *fakeAccessLogReporter) EnqueueMCP(e *alsv1.MCPLog) { r.event = e }
func (r *fakeAccessLogReporter) SkipMissingIdentity()       { r.missing++ }

func newTestProxy(
	t *testing.T,
	transport http.RoundTripper,
	maxBody int64,
	reporter AccessLogReporter,
	configs ...*aidataplane.Config,
) (*Proxy, *xdstest.Server) {
	t.Helper()

	return newTestProxyWithLogger(t, transport, maxBody, slog.New(slog.DiscardHandler), reporter, configs...)
}

func newTestProxyWithLogger(
	t *testing.T,
	transport http.RoundTripper,
	maxBody int64,
	logger *slog.Logger,
	reporter AccessLogReporter,
	configs ...*aidataplane.Config,
) (*Proxy, *xdstest.Server) {
	t.Helper()
	if len(configs) == 0 {
		client := xds.NewClient(nil, "test", logger)

		return New(Options{XDS: client, Client: &http.Client{Transport: transport}, MaxBodyBytes: maxBody, Logger: logger, Reporter: reporter}), nil
	}

	source := xdstest.New(t)
	source.Publish(t, *configs[0])
	client := xds.NewClient(source.Client, "test", logger)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- client.Run(ctx) }()
	t.Cleanup(func() {
		cancel()
		if err := <-done; !errors.Is(err, context.Canceled) {
			t.Errorf("Run(stopped client) error = %v, want context.Canceled", err)
		}
	})
	synctest.Wait()

	return New(Options{XDS: client, Client: &http.Client{Transport: transport}, MaxBodyBytes: maxBody, Logger: logger, Reporter: reporter}), source
}

func newTrustedMCPRequest(method, path, body string) *http.Request {
	request := httptest.NewRequest(method, path, strings.NewReader(body))
	request.Header.Set(aidataplane.ListenerPortHeader, "8080")
	request.Header.Set(aidataplane.HostNameHeader, testEntryHost)
	request.Header.Set("MCP-Protocol-Version", Version)
	request.Header.Set("Mcp-Method", methodListTools)

	return request
}

func rejectUnexpectedRequest(t *testing.T) http.RoundTripper {
	t.Helper()

	return roundTripFunc(func(*http.Request) (*http.Response, error) {
		t.Error("unexpected upstream request")

		return nil, errors.New("unexpected upstream request")
	})
}

func fixtureConfig(t *testing.T) *aidataplane.Config {
	t.Helper()

	return xdstest.LoadFixture(t, "../../pkg/aidataplane/testdata/v1.json")
}

func TestProxyMCPRateLimitExceededAndExemptMethods(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		resources := xdstest.Resources(t, *fixtureConfig(t))
		for _, res := range resources {
			if mr := res.GetMcpRoute(); mr != nil {
				mr.RateLimit = &aidataplanev1.RateLimitConfig{
					FailureMode: aidataplanev1.RateLimitFailureMode_RATE_LIMIT_FAILURE_MODE_FAIL_CLOSED,
					Rules: []*aidataplanev1.RateLimitRule{{
						Name:   "mcp-rpm",
						Metric: aidataplanev1.RateLimitMetric_RATE_LIMIT_METRIC_REQUESTS,
						Window: aidataplanev1.RateLimitWindow_RATE_LIMIT_WINDOW_MINUTE,
						Limit:  30,
					}},
				}
			}
		}

		policySvc := &fakeRateLimitService{
			reply: &policyv1.CheckLimitsReply{
				Allowed:         false,
				DeniedScope:     policyv1.LimitScope_LIMIT_SCOPE_MCP_ROUTE,
				DeniedSubjectId: "tools",
				DeniedRule:      "mcp-rpm",
				RetryAfter:      durationpb.New(2100 * time.Millisecond),
			},
		}
		reporter := &fakeAccessLogReporter{}
		proxy, source := newTestProxy(t, rejectUnexpectedRequest(t), 1024, reporter, fixtureConfig(t))
		proxy.rateLimiter = ratelimit.NewClient(policySvc, 50*time.Millisecond, slog.New(slog.DiscardHandler))
		source.PublishResources(t, resources)
		synctest.Wait()

		// 1. ping 与 server/discover 不触发限流。
		pingBody := `{"jsonrpc":"2.0","id":"ping-1","method":"ping","params":{"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28"}}}`
		pingReq := newTrustedMCPRequest(http.MethodPost, "/mcp", pingBody)
		pingReq.Header.Set("Mcp-Method", "ping")
		pingRecorder := httptest.NewRecorder()
		proxy.ServeHTTP(pingRecorder, pingReq)

		if pingRecorder.Code != http.StatusOK || len(policySvc.calls) != 0 {
			t.Fatalf("ServeHTTP(ping) = (status=%d, policyCalls=%d), want (200, 0)", pingRecorder.Code, len(policySvc.calls))
		}

		// 2. tools/list 触发 1 次限流判定，超限返回 429 + Retry-After + JSON-RPC -32010 并保留 id。
		listBody := `{"jsonrpc":"2.0","id":"list-42","method":"tools/list","params":{"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28"}}}`
		listReq := newTrustedMCPRequest(http.MethodPost, "/mcp", listBody)
		listReq.Header.Set("X-Request-ID", "11111111-2222-3333-4444-555555555556")
		listReq.Header.Set(accesslog.StartTimeHeader, time.Now().UTC().Format(time.RFC3339Nano))
		listRecorder := httptest.NewRecorder()
		proxy.ServeHTTP(listRecorder, listReq)

		if listRecorder.Code != http.StatusTooManyRequests {
			t.Fatalf("ServeHTTP(tools/list limited) status = %d, want 429, body = %s", listRecorder.Code, listRecorder.Body.String())
		}

		if got := listRecorder.Header().Get("Retry-After"); got != "3" {
			t.Errorf("Retry-After = %q, want 3", got)
		}

		var rpcErr jsonRPCErrorResponse
		if err := json.NewDecoder(listRecorder.Body).Decode(&rpcErr); err != nil {
			t.Fatalf("decode MCP 429 response: %v", err)
		}

		if string(rpcErr.ID) != `"list-42"` || rpcErr.Error.Code != codeRateLimitExceeded {
			t.Errorf("MCP 429 response = (id=%s, code=%d), want (\"list-42\", %d)", rpcErr.ID, rpcErr.Error.Code, codeRateLimitExceeded)
		}

		if reporter.event == nil || reporter.event.Reason != "RATE_LIMIT_EXCEEDED" || reporter.event.StatusCode != http.StatusTooManyRequests {
			t.Errorf("ALS MCP event = %+v, want reason=RATE_LIMIT_EXCEEDED status=429", reporter.event)
		}

		// 3. tools/call 触发限流并返回 429 + JSON-RPC -32010 + 原始数值 id。
		callReq := newTrustedMCPRequest(http.MethodPost, "/mcp", callToolBody)
		callReq.Header.Set("Mcp-Method", methodCallTool)
		callReq.Header.Set("Mcp-Name", "target-0__get_weather")
		callRecorder := httptest.NewRecorder()
		proxy.ServeHTTP(callRecorder, callReq)

		if callRecorder.Code != http.StatusTooManyRequests {
			t.Fatalf("ServeHTTP(tools/call limited) status = %d, want 429, body = %s", callRecorder.Code, callRecorder.Body.String())
		}

		var callErr jsonRPCErrorResponse
		if err := json.NewDecoder(callRecorder.Body).Decode(&callErr); err != nil {
			t.Fatalf("decode tools/call 429 response: %v", err)
		}

		if string(callErr.ID) != "1" || callErr.Error.Code != codeRateLimitExceeded {
			t.Errorf("tools/call 429 response = (id=%s, code=%d), want (1, %d)", callErr.ID, callErr.Error.Code, codeRateLimitExceeded)
		}

		// 4. FailClosed 策略不可用返回 503 + JSON-RPC -32603。
		policySvc.reply = nil
		policySvc.err = status.Error(codes.Unavailable, "redis down")
		call503Req := newTrustedMCPRequest(http.MethodPost, "/mcp", callToolBody)
		call503Req.Header.Set("Mcp-Method", methodCallTool)
		call503Req.Header.Set("Mcp-Name", "target-0__get_weather")
		call503Recorder := httptest.NewRecorder()
		proxy.ServeHTTP(call503Recorder, call503Req)

		if call503Recorder.Code != http.StatusServiceUnavailable {
			t.Fatalf("ServeHTTP(tools/call fail closed) status = %d, want 503", call503Recorder.Code)
		}

		var err503 jsonRPCErrorResponse
		if err := json.NewDecoder(call503Recorder.Body).Decode(&err503); err != nil {
			t.Fatalf("decode tools/call 503 response: %v", err)
		}

		if string(err503.ID) != "1" || err503.Error.Code != codeInternalError {
			t.Errorf("tools/call 503 response = (id=%s, code=%d), want (1, %d)", err503.ID, err503.Error.Code, codeInternalError)
		}
	})
}
