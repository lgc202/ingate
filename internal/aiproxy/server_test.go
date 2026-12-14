package aiproxy

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/google/go-cmp/cmp"
	"google.golang.org/protobuf/proto"

	aidataplanev1 "github.com/lgc202/ingate/api/aidataplane/v1"
	alsv1 "github.com/lgc202/ingate/api/als/v1"
	"github.com/lgc202/ingate/internal/aiproxy/mcp"
	"github.com/lgc202/ingate/internal/aiproxy/model"
	"github.com/lgc202/ingate/internal/aiproxy/xds"
	"github.com/lgc202/ingate/internal/aiproxy/xds/xdstest"
	"github.com/lgc202/ingate/internal/pkg/accesslog"
	"github.com/lgc202/ingate/internal/pkg/aidataplane"
	"github.com/lgc202/ingate/internal/pkg/version"
)

type testTransportFunc func(*http.Request) (*http.Response, error)

type unreadBody struct {
	*strings.Reader
	read bool
}

type testReporter struct {
	modelEvent *alsv1.ModelLog
	mcpEvents  []*alsv1.MCPLog
	missing    int
}

func TestClientPinsUnixSocketAndDoesNotRedirect(t *testing.T) {
	var calls atomic.Int32
	egress := unixListener(t, "egress.sock")
	peer := &httptest.Server{Listener: egress, Config: &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Header.Get("Accept-Encoding") != "" {
			t.Errorf("Do(Unix request) Accept-Encoding = %q, want no automatic negotiation", r.Header.Get("Accept-Encoding"))
		}

		w.Header().Set("Location", "http://another.invalid/redirected")
		w.WriteHeader(http.StatusTemporaryRedirect)
		if _, err := io.WriteString(w, "original redirect body"); err != nil {
			t.Errorf("WriteString(redirect body) error = %v", err)
		}
	})}}
	peer.Start()
	t.Cleanup(peer.Close)

	client := newEnvoyClient(egress.Addr().String())
	t.Cleanup(client.CloseIdleConnections)
	request, err := http.NewRequestWithContext(t.Context(), http.MethodPost, "http://not-a-network-destination.invalid/operation", strings.NewReader("prepared"))
	if err != nil {
		t.Fatalf("NewRequestWithContext(Unix request) error = %v", err)
	}

	response, err := client.Do(request)
	if err != nil {
		t.Fatalf("Do(Unix redirect) error = %v", err)
	}

	defer func() {
		if err := response.Body.Close(); err != nil {
			t.Errorf("Close(redirect response) error = %v", err)
		}
	}()
	body, err := io.ReadAll(response.Body)

	if err != nil || response.StatusCode != http.StatusTemporaryRedirect || string(body) != "original redirect body" || calls.Load() != 1 {
		t.Errorf("Do(Unix redirect) = (status %d, body %q, calls %d, error %v), want unchanged 307 and one call", response.StatusCode, body, calls.Load(), err)
	}

	transport := client.Transport.(*http.Transport)
	if transport.Proxy != nil || !transport.DisableCompression || client.Timeout != 0 {
		t.Errorf("newEnvoyClient() transport/timeout = (%+v, %v), want no environment proxy, decompression or overall timeout", transport, client.Timeout)
	}
}

func TestClientSocketFailureHasNoTCPFallback(t *testing.T) {
	client := newEnvoyClient("/does-not-exist/egress.sock")
	t.Cleanup(client.CloseIdleConnections)
	request, err := http.NewRequestWithContext(t.Context(), http.MethodPost, "http://untrusted.invalid/", nil)
	if err != nil {
		t.Fatalf("NewRequestWithContext(missing socket) error = %v", err)
	}

	_, err = client.Do(request)

	if networkError, ok := errors.AsType[*net.OpError](err); !ok || networkError.Net != "unix" {
		t.Errorf("Do(missing socket) error = %v, want Unix dial failure without TCP fallback", err)
	}
}

func TestServerDispatchesProtocolBeforeRouting(t *testing.T) {
	logger := slog.New(slog.DiscardHandler)
	report := &testReporter{}
	client := &http.Client{Transport: testTransportFunc(func(*http.Request) (*http.Response, error) {
		t.Error("unexpected upstream call")

		return nil, errors.New("unexpected upstream call")
	})}
	xdsClient := xds.NewClient(nil, "test", logger)
	server := newHTTPServer(
		unixListener(t, "dispatch.sock"),
		model.New(model.Options{XDS: xdsClient, Client: client, MaxBodyBytes: 1024, Logger: logger, Reporter: report}),
		mcp.New(mcp.Options{XDS: xdsClient, Client: client, MaxBodyBytes: 1024, Logger: logger, Reporter: report}),
	)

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
			report.mcpEvents = nil
			body := &unreadBody{Reader: strings.NewReader("unread")}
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
				(len(report.mcpEvents) > 0) != tt.wantMCPLog {
				t.Errorf("status=%d allow=%q bodyRead=%t MCP log=%v, want %d %q false %t",
					response.Code, response.Header().Get("Allow"), body.read, report.mcpEvents, tt.status, tt.allow, tt.wantMCPLog)
			}

			if tt.wantMCPLog {
				if !strings.Contains(response.Body.String(), `"jsonrpc":"2.0"`) {
					t.Errorf("MCP error body = %s", response.Body)
				}

				return
			}

			var result model.ErrorResponse
			if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil {
				t.Fatal(err)
			}

			if result.Error.Code == nil || *result.Error.Code != tt.modelCode || result.Error.Type != "invalid_request_error" {
				t.Errorf("OpenAI error body = %s, want %s", response.Body, tt.modelCode)
			}
		})
	}
}

func TestBackendAuthenticationOverHTTP(t *testing.T) {
	for _, style := range []struct {
		header string
		prefix string
	}{
		{header: "Authorization", prefix: "Bearer "},
		{header: "X-API-Key", prefix: "Token "},
	} {
		t.Run(style.header, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				const ref, key = "authentication/team-a/key", "private-provider-key"
				config := xdstest.LoadFixture(t, "../pkg/aidataplane/testdata/v1.json")
				resources := xdstest.Resources(t, *config)
				for _, resource := range resources {
					for _, target := range resource.GetModelRule().GetTargets().GetTargets() {
						target.AuthenticationRef = ref
						target.AuthenticationHeader = style.header
						target.AuthenticationPrefix = style.prefix
					}

					if route := resource.GetMcpRoute(); route != nil {
						target := route.Targets[0].GetEndpoint()
						target.AuthenticationRef = ref
						target.AuthenticationHeader = style.header
						target.AuthenticationPrefix = style.prefix
					}
				}

				credential := &aidataplanev1.Resource{
					Name: ref, Payload: &aidataplanev1.Resource_Authentication{Authentication: &aidataplanev1.Authentication{ApiKey: key}},
				}
				source := xdstest.New(t)
				source.PublishResources(t, append(resources, credential))
				xdsClient := startTestXDSClient(t, source)
				var logs bytes.Buffer
				logger := slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
				calls := 0
				client := &http.Client{Transport: testTransportFunc(func(req *http.Request) (*http.Response, error) {
					calls++
					if got := req.Header.Values(style.header); !slices.Equal(got, []string{style.prefix + key}) {
						t.Errorf("upstream %s did not receive exactly one configured authentication value", req.URL.Path)
					}

					if style.header != "Authorization" && req.Header.Get("Authorization") != "" {
						t.Errorf("upstream %s retained the client's authorization", req.URL.Path)
					}

					return &http.Response{
						StatusCode: http.StatusOK,
						Header:     http.Header{"Content-Type": {"application/json"}},
						Body:       io.NopCloser(strings.NewReader(`{}`)),
					}, nil
				})}
				server := newHTTPServer(
					unixListener(t, "auth.sock"),
					model.New(model.Options{XDS: xdsClient, Client: client, MaxBodyBytes: 1024, Logger: logger}),
					mcp.New(mcp.Options{XDS: xdsClient, Client: client, MaxBodyBytes: 1024, Logger: logger}),
				)

				for _, wantStatus := range []int{http.StatusOK, http.StatusServiceUnavailable} {
					for _, req := range []struct {
						protocol string
						path     string
						body     string
					}{
						{protocol: "model", path: aidataplane.ModelChatCompletionsPath, body: `{"model":"coding"}`},
						{protocol: "mcp", path: "/mcp", body: `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"target-0__search","_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28"}}}`},
					} {
						request := httptest.NewRequestWithContext(t.Context(), http.MethodPost, req.path, strings.NewReader(req.body))
						request.Header.Set(aidataplane.EntryProtocolHeader, req.protocol)
						request.Header.Set(aidataplane.ListenerPortHeader, "8080")
						request.Header.Set(aidataplane.HostNameHeader, "gateway/team-a/public/listener/api")
						request.Header.Set("Authorization", "Bearer forged-client-key")
						request.Header.Add(style.header, "forged")
						request.Header.Add(style.header, "another-forged-value")
						if req.protocol == "mcp" {
							request.Header.Set("Mcp-Method", "tools/call")
							request.Header.Set("Mcp-Name", "target-0__search")
							request.Header.Set("Mcp-Protocol-Version", mcp.Version)
							request.Header.Set("Content-Type", "application/json")
							request.Header.Set("Accept", "application/json, text/event-stream")
						}

						response := httptest.NewRecorder()
						server.ServeHTTP(response, request)
						if response.Code != wantStatus {
							t.Errorf("%s authentication HTTP status = %d, want %d", req.protocol, response.Code, wantStatus)
						}

						if strings.Contains(response.Body.String(), key) {
							t.Errorf("%s authentication response exposed the provider key", req.protocol)
						}
					}

					// 两条路由的认证引用保留在目标上，只撤销 ADS 凭据资源。
					source.PublishResources(t, resources)
					synctest.Wait()
				}

				if calls != 2 || strings.Contains(logs.String(), key) {
					t.Errorf("upstream calls = %d, want 2, and logs must omit the provider key", calls)
				}
			})
		})
	}
}

func TestResponsesPipelinePreservesUpstreamMessages(t *testing.T) {
	for _, tt := range []struct {
		name        string
		status      int
		contentType string
		body        string
	}{
		{name: "JSON", status: 200, contentType: "application/json", body: `{"id":"resp_1","model":"code-v2","output":[]}`},
		{name: "SSE", status: 200, contentType: "text/event-stream", body: "event: response.created\ndata: {\"type\":\"response.created\"}\n\nevent: response.completed\ndata: {\"type\":\"response.completed\"}\n\n"},
		{name: "provider error", status: 429, contentType: "application/json", body: `{"error":{"message":"rate limited","type":"rate_limit_error"}}`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var calls atomic.Int32
			egress := unixListener(t, "egress.sock")
			peerHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				body, err := io.ReadAll(r.Body)
				if err != nil {
					t.Errorf("ReadAll(Responses upstream request) error = %v", err)
					return
				}

				var fields map[string]json.RawMessage
				if err := json.Unmarshal(body, &fields); err != nil {
					t.Errorf("Unmarshal(Responses upstream request) error = %v", err)
					return
				}

				want := map[string]json.RawMessage{
					"model": json.RawMessage(`"code-v2"`), "input": json.RawMessage(`[{"role":"user","content":"hello"}]`),
					"stream": json.RawMessage(`true`), "previous_response_id": json.RawMessage(`"resp_previous"`),
					"vendor": json.RawMessage(`{"large":9007199254740993}`),
				}
				if diff := cmp.Diff(want, fields); diff != "" {
					t.Errorf("Responses upstream body mismatch (-want +got):\n%s", diff)
				}

				const target = "ai/target/89e156575b7ce006e67a7a224b1bead8bbd66687565a338b1ccf82e70f566f18"
				if r.Method != http.MethodPost || r.URL.Path != "/v1/responses" || r.URL.RawQuery != "" || r.Header.Get(aidataplane.TargetHeader) != target {
					t.Errorf("Responses upstream method/path/target = %s/%s/%q, want POST /v1/responses and selected target", r.Method, r.URL.Path, r.Header.Get(aidataplane.TargetHeader))
				}

				if r.Header.Get("Authorization") != "" || r.Header.Get(aidataplane.HostNameHeader) != "" || r.Header.Get(aidataplane.ListenerPortHeader) != "" {
					t.Errorf("Responses upstream retained client authentication or entry headers: %v", r.Header)
				}

				w.Header().Set("Content-Type", tt.contentType)
				w.Header().Set("X-Request-Id", "upstream-id")
				w.WriteHeader(tt.status)
				if _, err := io.WriteString(w, tt.body); err != nil {
					t.Errorf("WriteString(Responses upstream message) error = %v", err)
				}
			})
			peer := &httptest.Server{Listener: egress, Config: &http.Server{Handler: peerHandler}}
			peer.Start()
			t.Cleanup(peer.Close)
			ingress := unixListener(t, "ingress.sock")

			synctest.Test(t, func(t *testing.T) {
				httpServer, closeIdle := newServer(serverOptions{
					listener: ingress, xds: loadedConfig(t), egressSocket: egress.Addr().String(), maxRequestBodyBytes: 2048, logger: slog.Default(),
				})
				t.Cleanup(closeIdle)
				body := `{"model":"coding","input":[{"role":"user","content":"hello"}],"stream":true,"previous_response_id":"resp_previous","vendor":{"large":9007199254740993}}`
				request := httptest.NewRequest(http.MethodPost, "/v1/responses?ignored=client", strings.NewReader(body))
				request.Header.Set(aidataplane.EntryProtocolHeader, "model")
				request.Header.Set(aidataplane.ListenerPortHeader, "8080")
				request.Header.Set(aidataplane.HostNameHeader, "gateway/team-a/public/listener/api")
				request.Header.Set(aidataplane.TargetHeader, "spoofed")
				request.Header.Set("Authorization", "Bearer client-credential")
				response := httptest.NewRecorder()

				httpServer.ServeHTTP(response, request)

				if response.Code != tt.status || response.Body.String() != tt.body || calls.Load() != 1 {
					t.Errorf("Responses(%s) = (%d, %q, calls %d), want (%d, %q, calls 1)", tt.name, response.Code, response.Body, calls.Load(), tt.status, tt.body)
				}

				if response.Header().Get("Content-Type") != tt.contentType || response.Header().Get("X-Request-Id") != "upstream-id" {
					t.Errorf("Responses(%s) headers = %v, want unchanged end-to-end fields", tt.name, response.Header())
				}
			})
		})
	}
}

func TestResponsesPipelineDoesNotExposeOtherOperations(t *testing.T) {
	ingress := unixListener(t, "ingress.sock")
	synctest.Test(t, func(t *testing.T) {
		httpServer, closeIdle := newServer(serverOptions{
			listener: ingress, xds: loadedConfig(t), egressSocket: "/unused/egress.sock", maxRequestBodyBytes: 128, logger: slog.Default(),
		})
		t.Cleanup(closeIdle)
		for _, tt := range []struct {
			method string
			path   string
			status int
		}{
			{method: http.MethodGet, path: "/v1/responses", status: http.StatusMethodNotAllowed},
			{method: http.MethodGet, path: "/v1/responses/resp_1", status: http.StatusNotFound},
			{method: http.MethodDelete, path: "/v1/responses/resp_1", status: http.StatusNotFound},
			{method: http.MethodPost, path: "/v1/responses/resp_1/cancel", status: http.StatusNotFound},
			{method: http.MethodPost, path: "/v1/responses/input_tokens", status: http.StatusNotFound},
		} {
			request := httptest.NewRequest(tt.method, tt.path, strings.NewReader(`{"model":"coding"}`))
			request.Header.Set(aidataplane.EntryProtocolHeader, "model")
			request.Header.Set(aidataplane.ListenerPortHeader, "8080")
			request.Header.Set(aidataplane.HostNameHeader, "gateway/team-a/public/listener/api")
			response := httptest.NewRecorder()

			httpServer.ServeHTTP(response, request)

			if response.Code != tt.status {
				t.Errorf("Responses(%s %s) status = %d, want %d without forwarding", tt.method, tt.path, response.Code, tt.status)
			}
		}
	})
}

func TestResponsesPipelineRejectsInvalidRequests(t *testing.T) {
	ingress := unixListener(t, "ingress.sock")
	synctest.Test(t, func(t *testing.T) {
		// 出口不存在；若拒绝输入错误地被转发，会得到 502 而非以下稳定的本地结果。
		httpServer, closeIdle := newServer(serverOptions{
			listener: ingress, xds: loadedConfig(t), egressSocket: "/unused/egress.sock", maxRequestBodyBytes: 128, logger: slog.Default(),
		})
		t.Cleanup(closeIdle)
		for _, tt := range []struct {
			name   string
			body   string
			code   string
			status int
		}{
			{name: "unknown model", body: `{"model":"other"}`, code: "MODEL_NOT_FOUND", status: 404},
			{name: "invalid model", body: `{"model":23}`, code: "MODEL_INVALID_ARGUMENT", status: 400},
			{name: "background task", body: `{"model":"coding","background":true}`, code: "MODEL_INVALID_ARGUMENT", status: 400},
			{name: "body limit", body: strings.Repeat("x", 129), code: "MODEL_REQUEST_TOO_LARGE", status: 413},
		} {
			request := httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(tt.body))
			request.Header.Set(aidataplane.EntryProtocolHeader, "model")
			request.Header.Set(aidataplane.ListenerPortHeader, "8080")
			request.Header.Set(aidataplane.HostNameHeader, "gateway/team-a/public/listener/api")
			response := httptest.NewRecorder()

			httpServer.ServeHTTP(response, request)

			var result model.ErrorResponse
			if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil {
				t.Fatalf("Unmarshal(Responses %s error) = %v, want local model error", tt.name, err)
			}

			if response.Code != tt.status || result.Error.Code == nil || *result.Error.Code != tt.code {
				t.Errorf("Responses(%s) error = %d/%+v, want %d/%s", tt.name, response.Code, result.Error, tt.status, tt.code)
			}
		}
	})
}

func TestNewHTTPServerConnectsMCPPipeline(t *testing.T) {
	var calls atomic.Int32
	egress := unixListener(t, "egress.sock")
	peerHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("ReadAll(MCP pipeline) error = %v", err)
			return
		}

		if r.URL.Path != "/stream" || r.URL.RawQuery != "" {
			t.Errorf("MCP pipeline path = %q, want the configured backend path", r.URL)
		}

		const target = "ai/mcp-target/1602ef60fd2d69854ee71c19cf32d3c14f977260556424ca033acd6fd7d3cf6f"
		if r.Header.Get(aidataplane.TargetHeader) != target {
			t.Errorf("MCP pipeline target = %q, want the tools network target", r.Header.Get(aidataplane.TargetHeader))
		}

		if r.Header.Get(aidataplane.ListenerPortHeader) != "" || r.Header.Get(aidataplane.HostNameHeader) != "" {
			t.Errorf("MCP pipeline forwarded entry headers to egress: %v", r.Header)
		}

		if got := r.Header.Get("Content-Encoding"); got != "" {
			t.Errorf("Content-Encoding reached the MCP upstream: %q", got)
		}

		if r.Header.Get("Mcp-Protocol-Version") != "2026-07-28" {
			t.Errorf("MCP pipeline protocol header = %q, want forwarded metadata", r.Header.Get("Mcp-Protocol-Version"))
		}

		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		if _, err := w.Write(body); err != nil {
			t.Errorf("Write(MCP response) error = %v", err)
		}
	})
	peer := &httptest.Server{Listener: egress, Config: &http.Server{Handler: peerHandler}}
	peer.Start()
	t.Cleanup(peer.Close)
	ingress := unixListener(t, "ingress.sock")

	synctest.Test(t, func(t *testing.T) {
		httpServer, closeIdle := newServer(serverOptions{
			listener: ingress, xds: loadedConfig(t), egressSocket: egress.Addr().String(), maxRequestBodyBytes: 1024, logger: slog.Default(),
		})
		t.Cleanup(closeIdle)
		request := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"target-0__search","_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28"}}}`))
		request.Header.Set(aidataplane.ListenerPortHeader, "8080")
		request.Header.Set(aidataplane.HostNameHeader, "gateway/team-a/public/listener/api")
		request.Header.Set(aidataplane.EntryProtocolHeader, "mcp")
		request.Header.Set("Mcp-Protocol-Version", "2026-07-28")
		request.Header.Set("Mcp-Method", "tools/call")
		request.Header.Set("Mcp-Name", "target-0__search")
		request.Header.Set("Content-Encoding", "identity")
		response := httptest.NewRecorder()

		httpServer.ServeHTTP(response, request)

		if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), `"name":"search"`) || calls.Load() != 1 {
			t.Errorf("assembled MCP pipeline = (%d, %s, calls %d), want peer echo with upstream tool name and one call", response.Code, response.Body, calls.Load())
		}

		for _, tt := range []struct {
			name, body, version string
			encoding            []string
			status              int
		}{
			{name: "notification", body: `{"jsonrpc":"2.0","method":"notifications/cancelled","params":{"requestId":1}}`, version: mcp.Version, status: http.StatusAccepted},
			{name: "tools/call notification does not execute", body: `{"jsonrpc":"2.0","method":"tools/call","params":{"name":"target-0__search"}}`, version: mcp.Version, status: http.StatusAccepted},
			{name: "notification requires version", body: `{"jsonrpc":"2.0","method":"notify"}`, status: http.StatusBadRequest},
			{name: "null request ID is invalid", body: `{"jsonrpc":"2.0","id":null,"method":"notify"}`, version: mcp.Version, status: http.StatusBadRequest},
			{name: "gzip rejected", body: `{"jsonrpc":"2.0","method":"notify"}`, version: mcp.Version, encoding: []string{"gzip"}, status: http.StatusBadRequest},
			{name: "mixed encodings rejected", body: `{"jsonrpc":"2.0","method":"notify"}`, version: mcp.Version, encoding: []string{"identity", "br"}, status: http.StatusBadRequest},
		} {
			notification := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(tt.body))
			notification.Header = request.Header.Clone()
			notification.Header.Del("Mcp-Method")
			notification.Header.Del("Mcp-Name")
			notification.Header.Set("MCP-Protocol-Version", tt.version)
			notification.Header["Content-Encoding"] = tt.encoding
			response := httptest.NewRecorder()

			httpServer.ServeHTTP(response, notification)

			if response.Code != tt.status || calls.Load() != 1 || (response.Body.Len() == 0) != (tt.status == http.StatusAccepted) {
				t.Errorf("%s: status=%d body=%q, want status %d without forwarding", tt.name, response.Code, response.Body, tt.status)
			}
		}

		deleteRequest := httptest.NewRequest(http.MethodDelete, "/mcp", nil)
		deleteRequest.Header.Set(aidataplane.ListenerPortHeader, "8080")
		deleteRequest.Header.Set(aidataplane.HostNameHeader, "gateway/team-a/public/listener/api")
		deleteRequest.Header.Set(aidataplane.EntryProtocolHeader, "mcp")
		deleteResponse := httptest.NewRecorder()

		httpServer.ServeHTTP(deleteResponse, deleteRequest)

		if deleteResponse.Code != http.StatusMethodNotAllowed || calls.Load() != 1 || deleteResponse.Header().Get("Allow") != "POST" {
			t.Errorf("assembled MCP pipeline(DELETE) = (%d, calls %d), want 405 and no upstream call", deleteResponse.Code, calls.Load())
		}

		for _, tt := range []struct {
			name       string
			method     string
			path       string
			entry      bool
			origin     string
			wantStatus int
			wantCode   string
		}{
			{name: "missing entry", method: http.MethodPost, path: "/mcp", wantStatus: http.StatusBadRequest, wantCode: "INVALID_MCP_ENTRY"},
			{name: "unknown path", method: http.MethodPost, path: "/unknown", entry: true, wantStatus: http.StatusNotFound, wantCode: "MCP_ROUTE_NOT_FOUND"},
			{name: "trailing slash is a different entry", method: http.MethodPost, path: "/mcp/", entry: true, wantStatus: http.StatusNotFound, wantCode: "MCP_ROUTE_NOT_FOUND"},
			{name: "cross origin", method: http.MethodPost, path: "/mcp", entry: true, origin: "http://evil.example", wantStatus: http.StatusForbidden, wantCode: "MCP_ORIGIN_REJECTED"},
			{name: "non-post model path rejected by MCP entry", method: http.MethodGet, path: "/v1/chat/completions", entry: true, wantStatus: http.StatusMethodNotAllowed, wantCode: "MCP_METHOD_NOT_ALLOWED"},
		} {
			before := calls.Load()
			request := httptest.NewRequest(tt.method, tt.path, strings.NewReader(`{}`))
			request.Header.Set(aidataplane.EntryProtocolHeader, "mcp")
			if tt.entry {
				request.Header.Set(aidataplane.ListenerPortHeader, "8080")
				request.Header.Set(aidataplane.HostNameHeader, "gateway/team-a/public/listener/api")
			}

			if tt.origin != "" {
				request.Header.Set("Origin", tt.origin)
			}

			response := httptest.NewRecorder()

			httpServer.ServeHTTP(response, request)

			if response.Code != tt.wantStatus || calls.Load() != before {
				t.Errorf("assembled MCP pipeline(%s) status/calls = %d/%d, want %d without another peer call", tt.name, response.Code, calls.Load(), tt.wantStatus)
			}

			var result struct {
				JSONRPC string `json:"jsonrpc"`
				Error   struct {
					Code    int    `json:"code"`
					Message string `json:"message"`
				} `json:"error"`
			}
			if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil {
				t.Fatalf("decode local MCP error(%s): %v", tt.name, err)
			}

			if result.JSONRPC != "2.0" || result.Error.Code != -32600 || result.Error.Message == "" {
				t.Errorf("local MCP error(%s) = %+v, want code %s", tt.name, result.Error, tt.wantCode)
			}
		}
	})
}

// TestMCPPipelineStreamsBeforeCompletionAndCancelsUpstream 在对端保持连接时读取完整首帧，
// 再确认客户端取消能沿 MCP Handler 与 Service 到达 Unix 出口。
func TestMCPPipelineStreamsBeforeCompletionAndCancelsUpstream(t *testing.T) {
	deadline, stop := context.WithTimeout(t.Context(), 5*time.Second)
	defer stop()
	ctx, cancel := context.WithCancel(deadline)
	defer cancel()
	ended := make(chan struct{})
	egress := unixListener(t, "egress.sock")
	peerHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer close(ended)
		if r.URL.Path != "/stream" {
			t.Errorf("MCP stream path = %q, want the configured backend path", r.URL.Path)
		}

		w.Header().Set("Content-Type", "text/event-stream")
		if _, err := io.WriteString(w, "event: message\ndata: {\"jsonrpc\":\"2.0\",\"method\":\"notifications/message\",\"params\":{\"level\":\"info\",\"data\":\"started\"}}\n\n"); err != nil {
			t.Errorf("WriteString(first MCP event) error = %v", err)
			return
		}

		if err := http.NewResponseController(w).Flush(); err != nil {
			t.Errorf("Flush(first MCP event) error = %v", err)
			return
		}

		<-r.Context().Done()
	})
	peer := &httptest.Server{Listener: egress, Config: &http.Server{Handler: peerHandler}}
	peer.Start()
	t.Cleanup(peer.Close)
	ingress := unixListener(t, "ingress.sock")

	synctest.Test(t, func(t *testing.T) {
		httpServer, closeIdle := newServer(serverOptions{
			listener: ingress, xds: loadedConfig(t), egressSocket: egress.Addr().String(), maxRequestBodyBytes: 1024, logger: slog.Default(),
		})
		t.Cleanup(closeIdle)
		entry := &httptest.Server{Listener: ingress, Config: &http.Server{Handler: httpServer}}
		entry.Start()
		t.Cleanup(entry.Close)
		client := newEnvoyClient(ingress.Addr().String())

		t.Cleanup(client.CloseIdleConnections)
		request, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://ingate-ai-ingress/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"target-0__search","_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28"}}}`))
		if err != nil {
			t.Fatalf("NewRequestWithContext(MCP stream) error = %v", err)
		}

		request.Header.Set(aidataplane.ListenerPortHeader, "8080")
		request.Header.Set(aidataplane.HostNameHeader, "gateway/team-a/public/listener/api")
		request.Header.Set(aidataplane.EntryProtocolHeader, "mcp")
		request.Header.Set("Mcp-Protocol-Version", "2026-07-28")
		request.Header.Set("Mcp-Method", "tools/call")
		request.Header.Set("Mcp-Name", "target-0__search")
		response, err := client.Do(request)
		if err != nil {
			t.Fatalf("Do(MCP stream) error = %v", err)
		}

		defer func() {
			if err := response.Body.Close(); err != nil {
				t.Errorf("Close(MCP stream response) error = %v", err)
			}
		}()
		const event = "event: message\ndata: {\"jsonrpc\":\"2.0\",\"method\":\"notifications/message\",\"params\":{\"level\":\"info\",\"data\":\"started\"}}\n\n"
		first := make([]byte, len(event))
		_, err = io.ReadFull(response.Body, first)

		if err != nil || string(first) != event {
			t.Fatalf("ReadFull(MCP first event) = (%q, %v), want %q while upstream is still open", first, err, event)
		}

		cancel()

		select {
		case <-ended:
		case <-deadline.Done():
			t.Error("client cancellation did not reach the Unix peer through MCP Handler and Service")
		}
	})
}

// TestMCPPipelineExactEntriesAndResponses 使用双 UDS 验证协议标记只选择入口类型，
// 路径和目标仍须来自本次捕获配置；不允许透传客户端选择或回退到模型路径。
func TestMCPPipelineExactEntriesAndResponses(t *testing.T) {
	const call = `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"target-0__search","arguments":{},"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28"}}}`
	var calls atomic.Int32
	egress := unixListener(t, "egress.sock")
	peer := &httptest.Server{Listener: egress, Config: &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
			return
		}

		if r.URL.Path != "/stream/" || r.URL.RawQuery != "" {
			t.Errorf("outbound path=%s", r.URL)
		}

		if r.Header.Get(aidataplane.EntryProtocolHeader) != "" || r.Header.Get("X-Envoy-Max-Retries") != "" {
			t.Error("internal/control headers reached egress")
		}

		if r.Header.Get("Authorization") != "" {
			t.Error("caller key reached the MCP upstream")
		}

		if r.Header.Get("Mcp-Param-Unrecognized") != "=?base64?opaque?=" {
			t.Error("unknown MCP parameter header lost")
		}

		var rpc struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Params struct {
				Name string `json:"name"`
			} `json:"params"`
		}
		if err := json.Unmarshal(body, &rpc); err != nil || rpc.Method != "tools/call" || rpc.Params.Name != "search" || string(rpc.ID) != "1" ||
			r.Header.Get("Mcp-Method") != "tools/call" || r.Header.Get("Mcp-Name") != "search" || r.Header.Get("MCP-Protocol-Version") != mcp.Version {
			t.Errorf("outbound call = %s headers=%v (%v), want search with ID 1", body, r.Header, err)
		}

		if r.Header.Get("X-Test-Response") == "error" {
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Retry-After", "2")
			w.WriteHeader(http.StatusTooManyRequests)
			_, err = io.WriteString(w, `{"jsonrpc":"2.0","id":1,"error":{"code":-32000,"message":"busy"}}`)
		} else {
			w.Header().Set("Content-Type", "application/json")
			_, err = io.WriteString(w, `{"jsonrpc":"2.0","id":1,"result":{"tools":[]}}`)
		}

		if err != nil {
			t.Error(err)
		}
	})}}
	peer.Start()
	t.Cleanup(peer.Close)
	ingress := unixListener(t, "ingress.sock")

	synctest.Test(t, func(t *testing.T) {
		compiled := xdstest.LoadFixture(t, "../pkg/aidataplane/testdata/v1.json")

		host := &compiled.Listeners[0].Hosts[0]
		host.ModelRoutes = []aidataplane.ModelRoute{}
		route := host.MCPRoutes[0]
		route.Targets[0].BackendPath = "/stream/"
		host.MCPRoutes = []aidataplane.MCPRoute{}
		for i, path := range []string{"/mcp/", aidataplane.ModelResponsesPath, aidataplane.ModelChatCompletionsPath, aidataplane.ModelListPath, "/mcp/private"} {
			candidate := route
			candidate.Name = fmt.Sprintf("team-a/tools-%d", i)
			candidate.Path = path
			host.MCPRoutes = append(host.MCPRoutes, candidate)
		}

		source := xdstest.New(t)
		resources := xdstest.Resources(t, *compiled)
		for _, resource := range resources {
			if route := resource.GetMcpRoute(); route.GetPath() == "/mcp/private" {
				route.RequireConsumerAuth = true
				route.Grants = []*aidataplanev1.MCPRouteGrant{{ConsumerName: "allowed"}}
			}
		}

		for _, consumer := range []struct{ namespace, name string }{{"team-a", "allowed"}, {"team-a", "denied"}, {"team-b", "foreign"}} {
			key := &aidataplanev1.ConsumerKey{
				Namespace: consumer.namespace, Name: consumer.name + "-key", ConsumerName: consumer.name,
				KeyHash: fmt.Sprintf("%x", sha256.Sum256([]byte(consumer.name+"-token"))),
			}
			resources = append(resources, &aidataplanev1.Resource{
				Name:    "consumer-key/" + key.Namespace + "/" + key.Name,
				Payload: &aidataplanev1.Resource_ConsumerKey{ConsumerKey: key},
			})
		}

		source.PublishResources(t, resources)
		clientXDS := startTestXDSClient(t, source)

		server, closeIdle := newServer(serverOptions{
			listener: ingress, xds: clientXDS, egressSocket: egress.Addr().String(), maxRequestBodyBytes: 1024, logger: slog.Default(),
		})
		t.Cleanup(closeIdle)
		entry := &httptest.Server{Listener: ingress, Config: &http.Server{Handler: server}}
		entry.Start()
		t.Cleanup(entry.Close)
		client := newEnvoyClient(ingress.Addr().String())

		t.Cleanup(client.CloseIdleConnections)

		for _, tt := range []struct {
			name, method, path, body, reply, host string
			port, token, mcpMethod                string
			status                                int
			forward                               bool
		}{
			{name: "trailing slash", method: "POST", path: "/mcp/?ignored=yes", body: call, status: 200, forward: true},
			{name: "MCP-only responses path", method: "POST", path: aidataplane.ModelResponsesPath, body: call, status: 200, forward: true},
			{name: "MCP-only chat path", method: "POST", path: aidataplane.ModelChatCompletionsPath, body: call, status: 200, forward: true},
			{name: "MCP-only models POST", method: "POST", path: aidataplane.ModelListPath, body: call, status: 200, forward: true},
			{name: "MCP-only models GET", method: "GET", path: aidataplane.ModelListPath, status: 405},
			{name: "unsupported method", method: "POST", path: "/mcp/", body: `{"jsonrpc":"2.0","id":1,"method":"resources/list","params":{"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28"}}}`, mcpMethod: "resources/list", status: 200},
			{name: "upstream rejection", method: "POST", path: "/mcp/", body: call, reply: "error", status: 429, forward: true},
			{name: "GET", method: "GET", path: "/mcp/", status: 405},
			{name: "HEAD", method: "HEAD", path: "/mcp/", status: 405},
			{name: "OPTIONS", method: "OPTIONS", path: "/mcp/", status: 405},
			{name: "DELETE", method: "DELETE", path: aidataplane.ModelResponsesPath, status: 405},
			{name: "slash mismatch", method: "POST", path: "/mcp", body: call, status: 404},
			{name: "other namespace", method: "POST", path: "/mcp/", body: call, host: "gateway/team-b/public/listener/api", status: 404},
			{name: "other port", method: "POST", path: "/mcp/", body: call, port: "8081", status: 404},
			{name: "required key missing", method: "POST", path: "/mcp/private", body: call, status: 401},
			{name: "invalid key", method: "POST", path: "/mcp/private", body: call, token: "unknown-token", status: 401},
			{name: "foreign key", method: "POST", path: "/mcp/private", body: call, token: "foreign-token", status: 401},
			{name: "valid key without grant", method: "POST", path: "/mcp/private", body: call, mcpMethod: "tools/call", token: "denied-token", status: 403},
			{name: "granted direct call", method: "POST", path: "/mcp/private", body: call, mcpMethod: "tools/call", token: "allowed-token", status: 200, forward: true},
		} {
			before := calls.Load()
			request, err := http.NewRequestWithContext(t.Context(), tt.method, "http://example.com"+tt.path, strings.NewReader(tt.body))
			if err != nil {
				t.Fatal(err)
			}

			port := tt.port
			if port == "" {
				port = "8080"
			}

			hostName := tt.host
			if hostName == "" {
				hostName = "gateway/team-a/public/listener/api"
			}

			request.Header.Set(aidataplane.ListenerPortHeader, port)
			request.Header.Set(aidataplane.HostNameHeader, hostName)
			request.Header.Set(aidataplane.EntryProtocolHeader, "mcp")
			request.Header.Set("MCP-Protocol-Version", "2026-07-28")
			if tt.mcpMethod != "" {
				request.Header.Set("Mcp-Method", tt.mcpMethod)
			} else {
				request.Header.Set("Mcp-Method", "tools/call")
			}

			if tt.mcpMethod == "" || tt.mcpMethod == "tools/call" {
				request.Header.Set("Mcp-Name", "target-0__search")
			}

			if tt.token != "" {
				request.Header.Set("Authorization", "Bearer "+tt.token)
			}

			request.Header.Set("Mcp-Param-Unrecognized", "=?base64?opaque?=")
			request.Header.Set("Content-Type", "application/json")
			request.Header.Set("Accept", "application/json, text/event-stream")
			request.Header.Set("Origin", "http://example.com:80")
			request.Header.Set("X-Test-Response", tt.reply)
			request.Header.Set("X-Envoy-Max-Retries", "4")

			response, err := client.Do(request)
			if err != nil {
				t.Fatal(err)
			}

			received, err := io.ReadAll(response.Body)
			if err != nil {
				t.Fatal(err)
			}

			if err := response.Body.Close(); err != nil {
				t.Fatal(err)
			}

			if response.StatusCode != tt.status || (calls.Load() > before) != tt.forward {
				t.Fatalf("%s status/calls=%d/%d, body=%s", tt.name, response.StatusCode, calls.Load()-before, received)
			}

			if tt.status == 405 && response.Header.Get("Allow") != "POST" {
				t.Errorf("%s missing Allow: POST", tt.name)
			}

			if tt.status == 401 && response.Header.Get("WWW-Authenticate") != "Bearer" {
				t.Errorf("%s missing WWW-Authenticate: Bearer", tt.name)
			}

			if tt.status == http.StatusOK && tt.forward {
				want := `{"jsonrpc":"2.0","id":1,"result":{"tools":[]}}`
				if string(received) != want {
					t.Errorf("%s response = %s, want %s", tt.name, received, want)
				}
			}

			if tt.mcpMethod == "resources/list" && !strings.Contains(string(received), `"code":-32601`) {
				t.Errorf("unsupported method response = %s, want JSON-RPC code -32601", received)
			}

			if tt.status == 429 && (response.Header.Get("Retry-After") != "2" || !strings.Contains(string(received), `"message":"busy"`)) {
				t.Error("upstream rejection changed")
			}
		}
	})
}

func TestMCPPipelineAggregatesToolsAndIsolatesFailedTargets(t *testing.T) {
	const host = "gateway/team-a/public/listener/api"
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()

	egress := unixListener(t, "aggregate-out.sock")
	var failGitHub, failJira atomic.Bool
	var jiraStarted sync.Once
	jiraReached := make(chan struct{})
	peer := &httptest.Server{Listener: egress, Config: &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimPrefix(r.URL.Path, "/")
		var request struct {
			ID     json.RawMessage `json:"id"`
			Params struct {
				Name      string                     `json:"name"`
				Cursor    string                     `json:"cursor"`
				Arguments map[string]int             `json:"arguments"`
				Meta      map[string]json.RawMessage `json:"_meta"`
			} `json:"params"`
		}
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Errorf("decode %s request: %v", name, err)
			return
		}

		if (name != "github" && name != "jira") || r.Header.Get(aidataplane.TargetHeader) != "target-"+name ||
			r.Header.Get("X-Provider-Key") != "Token key-"+name || r.Header.Get("Authorization") != "" ||
			r.Header.Get("MCP-Protocol-Version") != mcp.Version || string(request.Params.Meta["io.modelcontextprotocol/protocolVersion"]) != `"2026-07-28"` {
			t.Errorf("invalid upstream target, credentials or mirrored version for %q", name)
			return
		}

		if (name == "github" && failGitHub.Load()) || (name == "jira" && failJira.Load()) {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}

		w.Header().Set("Content-Type", "application/json")
		switch r.Header.Get("Mcp-Method") {
		case "tools/list":
			if r.Header.Get("Mcp-Name") != "" || request.Params.Name != "" || request.Params.Arguments != nil || string(request.Params.Meta["io.modelcontextprotocol/clientCapabilities"]) != "{}" {
				t.Error("tools/list carried tool arguments or lacked client capabilities")
			}

			if name == "jira" {
				jiraStarted.Do(func() { close(jiraReached) })
				w.Header().Set("Content-Type", "text/event-stream")
				if request.Params.Cursor == "" {
					_, err := fmt.Fprintf(w, ": ready\r\n\r\ndata: {\"jsonrpc\":\"2.0\",\"id\":%s,\"result\":{\"tools\":[],\"nextCursor\":\"next\"}}\r\n\r\n", request.ID)
					if err != nil {
						t.Error(err)
					}

					return
				}

				if request.Params.Cursor != "next" {
					t.Errorf("jira cursor = %q, want next", request.Params.Cursor)
				}

				_, err := fmt.Fprintf(w, "data: {\"jsonrpc\":\"2.0\",\"id\":%s,\"result\":{\"tools\":[{\"name\":\"search\",\"description\":\"jira\"}]}}\n\n", request.ID)
				if err != nil {
					t.Error(err)
				}

				return
			}

			select {
			case <-jiraReached:
			case <-r.Context().Done():
				t.Error("github catalog did not overlap the jira request")
				return
			}

			if _, err := fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%s,"result":{"tools":[{"name":"search","description":"github"},{"name":"search","description":"duplicate"},{"name":"write"}]}}`, request.ID); err != nil {
				t.Error(err)
			}
		case "tools/call":
			if request.Params.Name != "search" || r.Header.Get("Mcp-Name") != "search" || request.Params.Arguments["limit"] != 2 ||
				string(request.Params.Meta["trace"]) != `"client"` || string(request.ID) != `"req-7"` {
				t.Errorf("tools/call to %s did not preserve the request fields or rewrite the name", name)
			}

			body := fmt.Sprintf(`{"jsonrpc":"2.0","id":%s,"result":{"backend":%q}}`, request.ID, name)
			if name == "jira" {
				w.Header().Set("Content-Type", "text/event-stream")
				body = "data: " + body + "\n\n"
			}

			if _, err := io.WriteString(w, body); err != nil {
				t.Error(err)
			}
		default:
			t.Errorf("unexpected upstream method %q", r.Header.Get("Mcp-Method"))
		}
	})}}
	peer.Start()
	t.Cleanup(peer.Close)

	resources := aggregateMCPPipelineResources(t)
	source := xdstest.New(t)
	source.PublishResources(t, resources)
	logger := slog.New(slog.DiscardHandler)
	clientXDS := xds.NewClient(source.Client, "test", logger)
	done := make(chan error, 1)
	go func() { done <- clientXDS.Run(ctx) }()
	t.Cleanup(func() {
		cancel()
		if err := <-done; !errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("xds.Client.Run() = %v", err)
		}
	})

	reporter := new(testReporter)
	server, closeIdle := newServer(serverOptions{
		listener: unixListener(t, "aggregate-in.sock"), xds: clientXDS, egressSocket: egress.Addr().String(), maxRequestBodyBytes: 4096, logger: logger, reporter: reporter,
	})
	t.Cleanup(closeIdle)
	waitForTargets := func(githubUnavailable, jiraUnavailable bool) {
		t.Helper()
		err := pollUntil(ctx, 3*time.Second, func() bool {
			view, loaded := clientXDS.Snapshot()
			if !loaded {
				return false
			}

			route, err := view.ResolveMCP(aidataplane.Entry{Port: 8080, HostName: host}, "/mcp", nil, time.Now())

			return err == nil && len(route.Targets) == 2 &&
				route.Targets[0].Unavailable == githubUnavailable && route.Targets[1].Unavailable == jiraUnavailable
		})
		if err != nil {
			t.Fatalf("wait for MCP targets unavailable=(%t,%t): %v", githubUnavailable, jiraUnavailable, err)
		}
	}

	send := func(path, method, name, cursor, token string) *httptest.ResponseRecorder {
		t.Helper()
		params := map[string]any{"_meta": map[string]any{
			"io.modelcontextprotocol/protocolVersion":    mcp.Version,
			"io.modelcontextprotocol/clientCapabilities": struct{}{},
			"trace": "client",
		}}
		if name != "" {
			params["name"], params["arguments"] = name, map[string]int{"limit": 2}
		}

		if cursor != "" {
			params["cursor"] = cursor
		}

		body, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": "req-7", "method": method, "params": params})
		if err != nil {
			t.Fatal(err)
		}

		request := httptest.NewRequestWithContext(ctx, http.MethodPost, path, strings.NewReader(string(body)))
		request.Header.Set(aidataplane.ListenerPortHeader, "8080")
		request.Header.Set(aidataplane.HostNameHeader, host)
		request.Header.Set(aidataplane.EntryProtocolHeader, "mcp")
		request.Header.Set("MCP-Protocol-Version", mcp.Version)
		request.Header.Set("Mcp-Method", method)
		request.Header.Set("X-Request-ID", "9dd9f723-e5cb-4c1a-bb47-47af8a2c077e")
		request.Header.Set(accesslog.StartTimeHeader, time.Now().Format(time.RFC3339Nano))
		if name != "" {
			request.Header.Set("Mcp-Name", name)
		}

		if token != "" {
			request.Header.Set("Authorization", "Bearer "+token)
		}

		response := httptest.NewRecorder()
		server.ServeHTTP(response, request)

		return response
	}

	waitForTargets(false, false)
	listed := send("/mcp", "tools/list", "", "", "")
	assertMCPPipelineTools(t, listed, "github__search", "jira__search")
	if !strings.Contains(listed.Body.String(), `"resultType":"complete"`) ||
		!strings.Contains(listed.Body.String(), `"cacheScope":"private"`) ||
		!strings.Contains(listed.Body.String(), `"ttlMs":0`) {
		t.Errorf("aggregated tools/list = %s, want MCP 2026-07-28 resultType and cache fields", listed.Body)
	}

	for _, prefix := range []string{"github", "jira"} {
		name := prefix + "__search"
		response := send("/mcp", "tools/call", name, "", "")
		if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), `"backend":"`+prefix+`"`) {
			t.Errorf("tools/call %s = %d %s, want successful call to %s", name, response.Code, response.Body, prefix)
		}

		if len(reporter.mcpEvents) == 0 {
			t.Fatal("MCP access log reporter received no events")
		}

		log := reporter.mcpEvents[len(reporter.mcpEvents)-1]
		if log.GetBackendName() != "team-a/"+prefix+"-network" || log.GetMcpName() != name || log.GetMcpMethod() != "tools/call" {
			t.Errorf("tools/call %s access log = %v, want matched network backend and exposed name", name, log)
		}
	}

	discovery := send("/mcp", "server/discover", "", "", "")
	if discovery.Code != http.StatusOK || discovery.Header().Get("Cache-Control") != "private, no-store" ||
		!strings.Contains(discovery.Body.String(), `"resultType":"complete"`) ||
		!strings.Contains(discovery.Body.String(), `"supportedVersions":["2026-07-28"]`) ||
		!strings.Contains(discovery.Body.String(), `"capabilities":{"tools":{}}`) ||
		!strings.Contains(discovery.Body.String(), `"cacheScope":"private"`) ||
		!strings.Contains(discovery.Body.String(), `"ttlMs":0`) {
		t.Errorf("aggregated discovery = %d %s, want MCP 2026-07-28 local discovery result", discovery.Code, discovery.Body)
	}

	var discoveryEnvelope struct {
		Result struct {
			Meta map[string]struct {
				Name    string `json:"name"`
				Version string `json:"version"`
			} `json:"_meta"`
		} `json:"result"`
	}
	if err := json.Unmarshal(discovery.Body.Bytes(), &discoveryEnvelope); err != nil {
		t.Fatalf("decode aggregated server/discover result: %v", err)
	}

	const serverInfoKey = "io.modelcontextprotocol/serverInfo"
	serverInfo := discoveryEnvelope.Result.Meta[serverInfoKey]
	if serverInfo.Name != "team-a/tools" || serverInfo.Version != version.Get().String() {
		t.Errorf("aggregated server/discover serverInfo = %+v, want name team-a/tools and version %q", serverInfo, version.Get().String())
	}

	ping := send("/mcp", "ping", "", "", "")
	if ping.Code != http.StatusOK || !strings.Contains(ping.Body.String(), `"id":"req-7","result":{}`) {
		t.Errorf("aggregated ping = %d %s, want local result with request ID", ping.Code, ping.Body)
	}

	assertMCPPipelineError(t, send("/mcp", "tools/list", "", "cursor", ""), http.StatusOK, -32602)
	assertMCPPipelineError(t, send("/mcp", "resources/list", "", "", ""), http.StatusOK, -32601)
	assertMCPPipelineError(t, send("/mcp", "tools/call", "other__search", "", ""), http.StatusOK, -32602)
	assertMCPPipelineError(t, send("/mcp", "tools/call", "github__write", "", ""), http.StatusOK, -32602)
	assertMCPPipelineTools(t, send("/secured", "tools/list", "", "", "allowed-token"), "github__search")
	assertMCPPipelineError(t, send("/secured", "tools/call", "jira__search", "", "allowed-token"), http.StatusForbidden, 0)
	if got := send("/secured", "tools/call", "github__search", "", "allowed-token"); got.Code != http.StatusOK {
		t.Errorf("tools/call granted exposed name = %d, want 200", got.Code)
	}

	for _, tc := range []struct{ path, token string }{{"/single", ""}, {"/single-secured", "allowed-token"}} {
		assertMCPPipelineTools(t, send(tc.path, "tools/list", "", "", tc.token), "github__search")
		assertMCPPipelineError(t, send(tc.path, "tools/call", "github__write", "", tc.token), http.StatusOK, -32602)
		if call := send(tc.path, "tools/call", "github__search", "", tc.token); call.Code != http.StatusOK {
			t.Errorf("single target call on %s = %d %s, want 200", tc.path, call.Code, call.Body)
		}

		response := send(tc.path, "server/discover", "", "", tc.token)
		if response.Code != http.StatusOK || strings.Contains(response.Body.String(), "listChanged") || strings.Contains(response.Body.String(), "resources") {
			t.Errorf("single %s discovery = %d %s, want only tools capability", tc.path, response.Code, response.Body)
		}
	}

	assertMCPPipelineError(t, send("/single", "tools/call", "search", "", ""), http.StatusOK, -32602)
	assertMCPPipelineError(t, send("/single-secured", "tools/call", "search", "", "allowed-token"), http.StatusForbidden, 0)

	failGitHub.Store(true)
	assertMCPPipelineTools(t, send("/mcp", "tools/list", "", "", ""), "jira__search")
	assertMCPPipelineError(t, send("/mcp", "tools/call", "github__search", "", ""), http.StatusServiceUnavailable, 0)
	failJira.Store(true)
	assertMCPPipelineError(t, send("/mcp", "tools/list", "", "", ""), http.StatusBadGateway, 0)
	failGitHub.Store(false)
	failJira.Store(false)

	resources = slices.DeleteFunc(resources, func(r *aidataplanev1.Resource) bool { return r.Name == "authentication/team-a/github" })
	source.PublishResources(t, resources)
	waitForTargets(true, false)
	assertMCPPipelineTools(t, send("/mcp", "tools/list", "", "", ""), "jira__search")
	assertMCPPipelineError(t, send("/mcp", "tools/call", "github__search", "", ""), http.StatusServiceUnavailable, 0)
	if got := send("/mcp", "tools/call", "jira__search", "", ""); got.Code != http.StatusOK {
		t.Errorf("tools/call jira with github credential missing = %d, want 200", got.Code)
	}

	resources = slices.DeleteFunc(resources, func(r *aidataplanev1.Resource) bool { return r.GetAuthentication() != nil })
	source.PublishResources(t, resources)
	waitForTargets(true, true)
	assertMCPPipelineError(t, send("/mcp", "tools/list", "", "", ""), http.StatusServiceUnavailable, 0)
}

func (f testTransportFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func (b *unreadBody) Read(p []byte) (int, error) {
	b.read = true

	return b.Reader.Read(p)
}

func (r *testReporter) EnqueueModel(e *alsv1.ModelLog) { r.modelEvent = e }
func (r *testReporter) EnqueueMCP(e *alsv1.MCPLog)     { r.mcpEvents = append(r.mcpEvents, e) }
func (r *testReporter) SkipMissingIdentity()           { r.missing++ }

func startTestXDSClient(t *testing.T, source *xdstest.Server) *xds.Client {
	t.Helper()
	client := xds.NewClient(source.Client, "test", slog.New(slog.DiscardHandler))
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

	return client
}

func aggregateMCPPipelineResources(t *testing.T) []*aidataplanev1.Resource {
	t.Helper()
	config := xdstest.LoadFixture(t, "../pkg/aidataplane/testdata/v1.json")
	resources := xdstest.Resources(t, *config)
	var routeResource *aidataplanev1.Resource
	for _, resource := range resources {
		if resource.GetMcpRoute() != nil {
			routeResource = resource
			break
		}
	}

	route := routeResource.GetMcpRoute()
	route.Targets = nil
	for _, name := range []string{"github", "jira"} {
		ref := "authentication/team-a/" + name
		route.Targets = append(route.Targets, &aidataplanev1.MCPTarget{
			ToolPrefix:   name,
			AllowedTools: []string{"search"},
			Resolution: &aidataplanev1.MCPTarget_Endpoint{Endpoint: &aidataplanev1.MCPTargetEndpoint{
				NetworkBackendName: "team-a/" + name + "-network", BackendPath: "/" + name, TargetName: "target-" + name,
				AuthenticationRef: ref, AuthenticationHeader: "X-Provider-Key", AuthenticationPrefix: "Token ",
			}},
		})
		resources = append(resources, &aidataplanev1.Resource{
			Name:    ref,
			Payload: &aidataplanev1.Resource_Authentication{Authentication: &aidataplanev1.Authentication{ApiKey: "key-" + name}},
		})
	}

	resources = append(resources, &aidataplanev1.Resource{
		Name: "consumer-key/team-a/allowed-key",
		Payload: &aidataplanev1.Resource_ConsumerKey{ConsumerKey: &aidataplanev1.ConsumerKey{
			Namespace: "team-a", Name: "allowed-key", ConsumerName: "allowed",
			KeyHash: fmt.Sprintf("%x", sha256.Sum256([]byte("allowed-token"))),
		}},
	})

	for _, tc := range []struct {
		name   string
		single bool
		grant  []string
	}{
		{name: "secured", grant: []string{"github__search"}},
		{name: "single", single: true},
		{name: "single-secured", single: true, grant: []string{"github__search", "github__write"}},
	} {
		resource := proto.CloneOf(routeResource)
		resource.Name = "mcp/team-a/" + tc.name
		route := resource.GetMcpRoute()
		route.Path, route.Origin.Name = "/"+tc.name, tc.name
		if tc.single {
			route.Targets = route.Targets[:1]
		}

		if tc.grant != nil {
			route.RequireConsumerAuth = true
			route.Grants = []*aidataplanev1.MCPRouteGrant{{ConsumerName: "allowed", Tools: tc.grant}}
		}

		resources = append(resources, resource)
	}

	return resources
}

func assertMCPPipelineTools(t *testing.T, response *httptest.ResponseRecorder, want ...string) {
	t.Helper()
	var catalog struct {
		ID     string `json:"id"`
		Result struct {
			Tools []struct {
				Name string `json:"name"`
			} `json:"tools"`
		} `json:"result"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &catalog); err != nil {
		t.Fatalf("decode tools/list %d %s: %v", response.Code, response.Body, err)
	}

	var names []string
	for _, tool := range catalog.Result.Tools {
		names = append(names, tool.Name)
	}

	if response.Code != http.StatusOK || catalog.ID != "req-7" || !slices.Equal(names, want) {
		t.Errorf("tools/list = %d id=%q tools=%v, want 200 id=req-7 tools=%v", response.Code, catalog.ID, names, want)
	}
}

func assertMCPPipelineError(t *testing.T, response *httptest.ResponseRecorder, status, code int) {
	t.Helper()
	if response.Code != status {
		t.Errorf("MCP response = %d %s, want status %d", response.Code, response.Body, status)
	}

	var rpc struct {
		ID    string `json:"id"`
		Error struct {
			Code int `json:"code"`
		} `json:"error"`
	}
	err := json.Unmarshal(response.Body.Bytes(), &rpc)
	if err != nil || rpc.ID != "req-7" || (code != 0 && rpc.Error.Code != code) {
		t.Errorf("MCP JSON-RPC error = %s (%v), want code %d and id req-7", response.Body, err, code)
	}
}
