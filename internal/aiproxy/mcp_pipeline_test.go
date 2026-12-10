package aiproxy

import (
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
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"google.golang.org/protobuf/proto"
	"k8s.io/apimachinery/pkg/util/wait"

	aidataplanev1 "github.com/lgc202/ingate/api/aidataplane/v1"
	alsv1 "github.com/lgc202/ingate/api/als/v1"
	"github.com/lgc202/ingate/internal/aiproxy/pkg/aiconfig"
	"github.com/lgc202/ingate/internal/aiproxy/pkg/configtest"
	"github.com/lgc202/ingate/internal/aiproxy/pkg/envoyclient"
	"github.com/lgc202/ingate/internal/aiproxy/pkg/mcpprotocol"
	"github.com/lgc202/ingate/internal/pkg/accesslog"
	"github.com/lgc202/ingate/internal/pkg/aidataplane"
	"github.com/lgc202/ingate/internal/pkg/version"
)

type mcpPipelineLogReporter struct {
	events []*alsv1.MCPLog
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
		httpServer, closeIdle, err := NewHTTPServer(ingress, loadedConfig(t), egress.Addr().String(), 1024, slog.Default(), nil)
		if err != nil {
			t.Fatalf("NewHTTPServer(valid dependencies) error = %v", err)
		}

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
			{name: "notification", body: `{"jsonrpc":"2.0","method":"notifications/cancelled","params":{"requestId":1}}`, version: mcpprotocol.Version, status: http.StatusAccepted},
			{name: "tools/call notification does not execute", body: `{"jsonrpc":"2.0","method":"tools/call","params":{"name":"target-0__search"}}`, version: mcpprotocol.Version, status: http.StatusAccepted},
			{name: "notification requires version", body: `{"jsonrpc":"2.0","method":"notify"}`, status: http.StatusBadRequest},
			{name: "null request ID is invalid", body: `{"jsonrpc":"2.0","id":null,"method":"notify"}`, version: mcpprotocol.Version, status: http.StatusBadRequest},
			{name: "gzip rejected", body: `{"jsonrpc":"2.0","method":"notify"}`, version: mcpprotocol.Version, encoding: []string{"gzip"}, status: http.StatusBadRequest},
			{name: "mixed encodings rejected", body: `{"jsonrpc":"2.0","method":"notify"}`, version: mcpprotocol.Version, encoding: []string{"identity", "br"}, status: http.StatusBadRequest},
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
		httpServer, closeIdle, err := NewHTTPServer(ingress, loadedConfig(t), egress.Addr().String(), 1024, slog.Default(), nil)
		if err != nil {
			t.Fatalf("NewHTTPServer(MCP stream) error = %v", err)
		}

		t.Cleanup(closeIdle)
		entry := &httptest.Server{Listener: ingress, Config: &http.Server{Handler: httpServer}}
		entry.Start()
		t.Cleanup(entry.Close)
		client := envoyclient.New(ingress.Addr().String())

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

		message, err := mcpprotocol.ParseMessage(r.Header, body)
		if err != nil || message.Method != mcpprotocol.MethodCallTool || message.Name != "search" || string(message.ID) != "1" {
			t.Errorf("outbound call = %s (%v), want search with ID 1", body, err)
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
		compiled := configtest.LoadFixture(t, "../pkg/aidataplane/testdata/v1.json")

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

		source := configtest.New(t)
		resources := configtest.Resources(t, *compiled)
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
		loader := aiconfig.NewLoader(source.Client, "test", slog.Default())
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan error, 1)
		go func() { done <- loader.Run(ctx) }()
		t.Cleanup(func() {
			cancel()
			if err := <-done; !errors.Is(err, context.Canceled) {
				t.Error(err)
			}
		})
		synctest.Wait()

		server, closeIdle, err := NewHTTPServer(ingress, loader, egress.Addr().String(), 1024, slog.Default(), nil)
		if err != nil {
			t.Fatal(err)
		}

		t.Cleanup(closeIdle)
		entry := &httptest.Server{Listener: ingress, Config: &http.Server{Handler: server}}
		entry.Start()
		t.Cleanup(entry.Close)
		client := envoyclient.New(ingress.Addr().String())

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
			r.Header.Get("MCP-Protocol-Version") != mcpprotocol.Version || string(request.Params.Meta["io.modelcontextprotocol/protocolVersion"]) != `"2026-07-28"` {
			t.Errorf("invalid upstream target, credentials or mirrored version for %q", name)

			return
		}

		if (name == "github" && failGitHub.Load()) || (name == "jira" && failJira.Load()) {
			w.WriteHeader(http.StatusInternalServerError)

			return
		}

		w.Header().Set("Content-Type", "application/json")
		switch r.Header.Get("Mcp-Method") {
		case mcpprotocol.MethodListTools:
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
		case mcpprotocol.MethodCallTool:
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
	source := configtest.New(t)
	source.PublishResources(t, resources)
	logger := slog.New(slog.DiscardHandler)
	loader := aiconfig.NewLoader(source.Client, "test", logger)
	done := make(chan error, 1)
	go func() { done <- loader.Run(ctx) }()
	t.Cleanup(func() {
		cancel()
		if err := <-done; !errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("Loader.Run() = %v", err)
		}
	})

	reporter := new(mcpPipelineLogReporter)
	server, closeIdle, err := NewHTTPServer(unixListener(t, "aggregate-in.sock"), loader, egress.Addr().String(), 4096, logger, reporter)
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(closeIdle)
	waitForTargets := func(githubUnavailable, jiraUnavailable bool) {
		t.Helper()
		err := wait.PollUntilContextTimeout(ctx, time.Millisecond, 3*time.Second, true, func(context.Context) (bool, error) {
			view, loaded := loader.Capture()
			if !loaded {
				return false, nil
			}

			route, err := view.ResolveMCP(8080, host, "/mcp", nil, time.Now())

			return err == nil && len(route.Targets) == 2 &&
				route.Targets[0].Unavailable == githubUnavailable && route.Targets[1].Unavailable == jiraUnavailable, nil
		})
		if err != nil {
			t.Fatalf("wait for MCP targets unavailable=(%t,%t): %v", githubUnavailable, jiraUnavailable, err)
		}
	}

	send := func(path, method, name, cursor, token string) *httptest.ResponseRecorder {
		t.Helper()
		params := map[string]any{"_meta": map[string]any{
			"io.modelcontextprotocol/protocolVersion":    mcpprotocol.Version,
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
		request.Header.Set("MCP-Protocol-Version", mcpprotocol.Version)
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
	listed := send("/mcp", mcpprotocol.MethodListTools, "", "", "")
	assertMCPPipelineTools(t, listed, "github__search", "jira__search")
	if !strings.Contains(listed.Body.String(), `"resultType":"complete"`) ||
		!strings.Contains(listed.Body.String(), `"cacheScope":"private"`) ||
		!strings.Contains(listed.Body.String(), `"ttlMs":0`) {
		t.Errorf("aggregated tools/list = %s, want MCP 2026-07-28 resultType and cache fields", listed.Body)
	}

	for _, prefix := range []string{"github", "jira"} {
		name := prefix + "__search"
		response := send("/mcp", mcpprotocol.MethodCallTool, name, "", "")
		if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), `"backend":"`+prefix+`"`) {
			t.Errorf("tools/call %s = %d %s, want successful call to %s", name, response.Code, response.Body, prefix)
		}

		if len(reporter.events) == 0 {
			t.Fatal("MCP access log reporter received no events")
		}

		log := reporter.events[len(reporter.events)-1]
		if log.GetBackendName() != "team-a/"+prefix+"-network" || log.GetMcpName() != name || log.GetMcpMethod() != mcpprotocol.MethodCallTool {
			t.Errorf("tools/call %s access log = %v, want matched network backend and exposed name", name, log)
		}
	}

	discovery := send("/mcp", mcpprotocol.MethodDiscover, "", "", "")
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

	assertMCPPipelineError(t, send("/mcp", mcpprotocol.MethodListTools, "", "cursor", ""), http.StatusOK, mcpprotocol.CodeInvalidParams)
	assertMCPPipelineError(t, send("/mcp", "resources/list", "", "", ""), http.StatusOK, mcpprotocol.CodeMethodNotFound)
	assertMCPPipelineError(t, send("/mcp", mcpprotocol.MethodCallTool, "other__search", "", ""), http.StatusOK, mcpprotocol.CodeInvalidParams)
	assertMCPPipelineError(t, send("/mcp", mcpprotocol.MethodCallTool, "github__write", "", ""), http.StatusOK, mcpprotocol.CodeInvalidParams)
	assertMCPPipelineTools(t, send("/secured", mcpprotocol.MethodListTools, "", "", "allowed-token"), "github__search")
	assertMCPPipelineError(t, send("/secured", mcpprotocol.MethodCallTool, "jira__search", "", "allowed-token"), http.StatusForbidden, 0)
	if got := send("/secured", mcpprotocol.MethodCallTool, "github__search", "", "allowed-token"); got.Code != http.StatusOK {
		t.Errorf("tools/call granted exposed name = %d, want 200", got.Code)
	}

	for _, tc := range []struct{ path, token string }{{"/single", ""}, {"/single-secured", "allowed-token"}} {
		assertMCPPipelineTools(t, send(tc.path, mcpprotocol.MethodListTools, "", "", tc.token), "github__search")
		assertMCPPipelineError(t, send(tc.path, mcpprotocol.MethodCallTool, "github__write", "", tc.token), http.StatusOK, mcpprotocol.CodeInvalidParams)
		if call := send(tc.path, mcpprotocol.MethodCallTool, "github__search", "", tc.token); call.Code != http.StatusOK {
			t.Errorf("single target call on %s = %d %s, want 200", tc.path, call.Code, call.Body)
		}

		response := send(tc.path, mcpprotocol.MethodDiscover, "", "", tc.token)
		if response.Code != http.StatusOK || strings.Contains(response.Body.String(), "listChanged") || strings.Contains(response.Body.String(), "resources") {
			t.Errorf("single %s discovery = %d %s, want only tools capability", tc.path, response.Code, response.Body)
		}
	}

	assertMCPPipelineError(t, send("/single", mcpprotocol.MethodCallTool, "search", "", ""), http.StatusOK, mcpprotocol.CodeInvalidParams)
	assertMCPPipelineError(t, send("/single-secured", mcpprotocol.MethodCallTool, "search", "", "allowed-token"), http.StatusForbidden, 0)

	failGitHub.Store(true)
	assertMCPPipelineTools(t, send("/mcp", mcpprotocol.MethodListTools, "", "", ""), "jira__search")
	assertMCPPipelineError(t, send("/mcp", mcpprotocol.MethodCallTool, "github__search", "", ""), http.StatusServiceUnavailable, 0)
	failJira.Store(true)
	assertMCPPipelineError(t, send("/mcp", mcpprotocol.MethodListTools, "", "", ""), http.StatusBadGateway, 0)
	failGitHub.Store(false)
	failJira.Store(false)

	resources = slices.DeleteFunc(resources, func(r *aidataplanev1.Resource) bool { return r.Name == "authentication/team-a/github" })
	source.PublishResources(t, resources)
	waitForTargets(true, false)
	assertMCPPipelineTools(t, send("/mcp", mcpprotocol.MethodListTools, "", "", ""), "jira__search")
	assertMCPPipelineError(t, send("/mcp", mcpprotocol.MethodCallTool, "github__search", "", ""), http.StatusServiceUnavailable, 0)
	if got := send("/mcp", mcpprotocol.MethodCallTool, "jira__search", "", ""); got.Code != http.StatusOK {
		t.Errorf("tools/call jira with github credential missing = %d, want 200", got.Code)
	}

	resources = slices.DeleteFunc(resources, func(r *aidataplanev1.Resource) bool { return r.GetAuthentication() != nil })
	source.PublishResources(t, resources)
	waitForTargets(true, true)
	assertMCPPipelineError(t, send("/mcp", mcpprotocol.MethodListTools, "", "", ""), http.StatusServiceUnavailable, 0)
}

func (r *mcpPipelineLogReporter) Begin() bool                    { return true }
func (r *mcpPipelineLogReporter) End()                           {}
func (r *mcpPipelineLogReporter) Enqueue(*alsv1.ModelLog)        {}
func (r *mcpPipelineLogReporter) SkipMissingIdentity()           {}
func (r *mcpPipelineLogReporter) EnqueueMCP(event *alsv1.MCPLog) { r.events = append(r.events, event) }

func aggregateMCPPipelineResources(t *testing.T) []*aidataplanev1.Resource {
	t.Helper()
	config := configtest.LoadFixture(t, "../pkg/aidataplane/testdata/v1.json")
	resources := configtest.Resources(t, *config)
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
