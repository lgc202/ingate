package server_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"buf.build/go/protovalidate"
	"github.com/google/go-cmp/cmp"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"google.golang.org/protobuf/types/known/emptypb"
	"google.golang.org/protobuf/types/known/timestamppb"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	adminv1 "github.com/lgc202/ingate/api/admin/v1"
	aidataplanev1 "github.com/lgc202/ingate/api/aidataplane/v1"
	"github.com/lgc202/ingate/internal/aiproxy/pkg/mcpprotocol"
	"github.com/lgc202/ingate/pkg/apis/gateway"
	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
	"github.com/lgc202/ingate/pkg/apis/gateway/validation"
)

func TestDiscoverMCPToolsReadsAllPagesFromConfiguredBackend(t *testing.T) {
	upstream := mcp.NewServer(&mcp.Implementation{Name: "mcp-test", Version: "1"}, &mcp.ServerOptions{
		PageSize:                  1,
		SupportedProtocolVersions: []string{mcpprotocol.Version},
	})
	for _, name := range []string{"search_docs", "read_doc"} {
		mcp.AddTool(upstream, &mcp.Tool{Name: name}, func(context.Context, *mcp.CallToolRequest, struct{}) (*mcp.CallToolResult, any, error) {
			t.Error("discovery executed a tool")
			return &mcp.CallToolResult{}, nil, nil
		})
	}

	mcpHandler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return upstream }, &mcp.StreamableHTTPOptions{
		Stateless: true,
	})
	var calls atomic.Int32
	unblock := make(chan struct{})
	peer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" {
			t.Error("discovery forwarded credentials")
		}

		switch r.URL.EscapedPath() {
		case "/redirect":
			http.Redirect(w, r, "/tools/%2F/", http.StatusTemporaryRedirect)
		case "/slow":
			select {
			case <-r.Context().Done():
			case <-unblock:
			}
		case "/fail":
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte("secret-upstream-response"))
		case "/tools/%2F/":
			mcpHandler.ServeHTTP(w, r)
		default:
			t.Errorf("outbound path = %q, want configured upstream path", r.URL.EscapedPath())
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(peer.Close)
	t.Cleanup(func() { close(unblock) })

	port := peer.Listener.Addr().(*net.TCPAddr).Port
	server, _ := crudTestServer(t, &gatewayv1alpha1.Backend{
		ObjectMeta: metav1.ObjectMeta{Namespace: "team-a", Name: "docs"},
		Spec: gatewayv1alpha1.BackendSpec{
			Endpoints: []gatewayv1alpha1.Endpoint{{Address: "127.0.0.1", Port: int32(port), Weight: 1}},
		},
	})

	const endpoint = "/api/admin/v1/namespaces/team-a/backends/docs:discoverMCPTools"
	request := httptest.NewRequest(http.MethodPost, endpoint, strings.NewReader(`{"path":"/tools/%2F/"}`))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Cookie", "session=admin")
	request.Header.Set("Authorization", "Bearer caller")
	response := httptest.NewRecorder()

	server.ServeHTTP(response, request)

	requireHTTPStatus(t, response, http.StatusOK)
	var reply adminv1.DiscoverMCPToolsReply
	decodeReply(t, response, &reply)
	if diff := cmp.Diff([]string{"read_doc", "search_docs"}, reply.GetToolNames()); diff != "" {
		t.Errorf("tool names mismatch (-want +got):\n%s", diff)
	}

	if got := calls.Load(); got != 3 {
		t.Errorf("upstream calls = %d, want 3 (discovery and two pages)", got)
	}

	for _, tt := range []struct {
		name, path, body string
		status           int
		reason           string
		calls            int32
	}{
		{name: "backend in another namespace", path: "/api/admin/v1/namespaces/team-b/backends/docs:discoverMCPTools", body: `{}`, status: http.StatusNotFound, reason: "BACKEND_NOT_FOUND"},
		{name: "authority in path", path: endpoint, body: `{"path":"//example.test/mcp"}`, status: http.StatusBadRequest, reason: "MCP_ROUTE_INVALID_ARGUMENT"},
		{name: "upstream redirect", path: endpoint, body: `{"path":"/redirect"}`, status: http.StatusBadGateway, reason: "MCP_TOOL_DISCOVERY_FAILED", calls: 1},
		{name: "upstream failure hides details", path: endpoint, body: `{"path":"/fail"}`, status: http.StatusBadGateway, reason: "MCP_TOOL_DISCOVERY_FAILED", calls: 1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			before := calls.Load()

			response := requestResource(server, http.MethodPost, tt.path, tt.body)

			requireHTTPStatus(t, response, tt.status)
			assertErrorReason(t, response, tt.reason)
			if strings.Contains(response.Body.String(), "secret-upstream-response") {
				t.Errorf("response body leaked upstream details: %s", response.Body.String())
			}

			if got := calls.Load() - before; got != tt.calls {
				t.Errorf("upstream calls = %d, want %d", got, tt.calls)
			}
		})
	}

	t.Run("canceled request maps to 499", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		cancel()

		before := calls.Load()
		req := httptest.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(`{"path":"/tools/%2F/"}`))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()

		server.ServeHTTP(rec, req)

		requireHTTPStatus(t, rec, 499)
		assertErrorReason(t, rec, "REQUEST_CANCELED")
		if got := calls.Load() - before; got != 0 {
			t.Errorf("upstream calls = %d, want 0", got)
		}
	})

	t.Run("timed out request maps to 504", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
		defer cancel()

		req := httptest.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(`{"path":"/slow"}`))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()

		server.ServeHTTP(rec, req)

		requireHTTPStatus(t, rec, http.StatusGatewayTimeout)
		assertErrorReason(t, rec, "DEADLINE_EXCEEDED")
	})
}

func TestMCPToolGrantConstraintsMatchAcrossBoundaries(t *testing.T) {
	maxTools := make([]string, 128)
	for i := range maxTools {
		maxTools[i] = fmt.Sprintf("tool_%03d", i)
	}

	tooManyTools := append(append([]string(nil), maxTools...), "tool_128")
	maxGrants := make([]string, 128)
	for i := range maxGrants {
		maxGrants[i] = fmt.Sprintf("consumer-%03d", i)
	}

	tooManyGrants := append(append([]string(nil), maxGrants...), "consumer-128")

	for _, tt := range []struct {
		name      string
		required  bool
		consumers []string
		tools     []string
		wantValid bool
	}{
		{name: "whole-route grant", required: true, consumers: []string{"caller"}, wantValid: true},
		{name: "valid tool name", required: true, consumers: []string{"caller"}, tools: []string{"read_doc.v1-beta"}, wantValid: true},
		{name: "max tool name length 128", required: true, consumers: []string{"caller"}, tools: []string{strings.Repeat("a", 128)}, wantValid: true},
		{name: "tool name length 129", required: true, consumers: []string{"caller"}, tools: []string{strings.Repeat("a", 129)}},
		{name: "empty tool name", required: true, consumers: []string{"caller"}, tools: []string{""}},
		{name: "space in tool name", required: true, consumers: []string{"caller"}, tools: []string{"read doc"}},
		{name: "slash in tool name", required: true, consumers: []string{"caller"}, tools: []string{"docs/read"}},
		{name: "non-ASCII tool name", required: true, consumers: []string{"caller"}, tools: []string{"工具"}},
		{name: "duplicate tool name", required: true, consumers: []string{"caller"}, tools: []string{"search", "search"}},
		{name: "case-sensitive distinct tool names", required: true, consumers: []string{"caller"}, tools: []string{"Search", "search"}, wantValid: true},
		{name: "max 128 tools", required: true, consumers: []string{"caller"}, tools: maxTools, wantValid: true},
		{name: "129 tools exceeds limit", required: true, consumers: []string{"caller"}, tools: tooManyTools},
		{name: "max 128 grants", required: true, consumers: maxGrants, wantValid: true},
		{name: "129 grants exceeds limit", required: true, consumers: tooManyGrants},
		{name: "grants forbidden when auth is None", required: false, consumers: []string{"caller"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			adminAuth := &adminv1.MCPRouteAuthentication{Mode: adminv1.ClientAuthMode_CLIENT_AUTH_MODE_NONE}
			domainAuth := &gateway.MCPRouteAuthentication{Mode: gateway.ClientAuthModeNone}
			dataPlaneRoute := &aidataplanev1.MCPRoute{
				EntryRefs: []*aidataplanev1.EntryReference{{Port: 8080, HostName: "gateway/team-a/edge/listener/http"}},
				Origin:    &aidataplanev1.Origin{Namespace: "team-a", Name: "tools", CreationTime: timestamppb.Now()},
				Path:      "/mcp",
				Outcome:   &aidataplanev1.MCPRoute_Unavailable{Unavailable: &emptypb.Empty{}},
			}
			if tt.required {
				adminAuth.Mode = adminv1.ClientAuthMode_CLIENT_AUTH_MODE_REQUIRED
				domainAuth.Mode = gateway.ClientAuthModeRequired
				dataPlaneRoute.RequireConsumerAuth = true
			}

			for _, consumer := range tt.consumers {
				adminAuth.Grants = append(adminAuth.Grants, &adminv1.MCPRouteGrant{ConsumerName: consumer, Tools: tt.tools})
				domainAuth.Grants = append(domainAuth.Grants, gateway.MCPRouteGrant{ConsumerName: consumer, Tools: tt.tools})
				dataPlaneRoute.Grants = append(dataPlaneRoute.Grants, &aidataplanev1.MCPRouteGrant{ConsumerName: consumer, Tools: tt.tools})
			}

			domainRoute := &gateway.MCPRoute{
				ObjectMeta: metav1.ObjectMeta{Namespace: "team-a", Name: "tools"},
				Spec: gateway.MCPRouteSpec{
					ParentRefs:     []gateway.ParentReference{{Name: "edge"}},
					BackendRefs:    []gateway.MCPBackendReference{{Name: "docs"}},
					Authentication: domainAuth,
				},
			}

			adminErr := protovalidate.Validate(adminAuth)
			domainErrs := validation.ValidateMCPRoute(domainRoute)
			dataPlaneErr := protovalidate.Validate(dataPlaneRoute)

			if (adminErr == nil) != tt.wantValid {
				t.Errorf("admin proto validate(%s) error = %v, wantValid = %v", tt.name, adminErr, tt.wantValid)
			}

			if (len(domainErrs) == 0) != tt.wantValid {
				t.Errorf("domain validation(%s) errs = %v, wantValid = %v", tt.name, domainErrs, tt.wantValid)
			}

			if (dataPlaneErr == nil) != tt.wantValid {
				t.Errorf("aidataplane proto validate(%s) error = %v, wantValid = %v", tt.name, dataPlaneErr, tt.wantValid)
			}
		})
	}
}

func assertErrorReason(t *testing.T, response *httptest.ResponseRecorder, wantReason string) {
	t.Helper()

	var payload struct {
		Reason string `json:"reason"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode error body %q: %v", response.Body.String(), err)
	}

	if payload.Reason != wantReason {
		t.Errorf("error reason = %q, want %q", payload.Reason, wantReason)
	}
}
