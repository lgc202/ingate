package server_test

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"buf.build/go/protovalidate"
	gocmp "github.com/google/go-cmp/cmp"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"google.golang.org/protobuf/types/known/emptypb"
	"google.golang.org/protobuf/types/known/timestamppb"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/utils/ptr"

	adminv1 "github.com/lgc202/ingate/api/admin/v1"
	aidataplanev1 "github.com/lgc202/ingate/api/aidataplane/v1"
	"github.com/lgc202/ingate/internal/aiproxy/pkg/mcpprotocol"
	"github.com/lgc202/ingate/pkg/apis/gateway"
	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
	"github.com/lgc202/ingate/pkg/apis/gateway/validation"
)

func TestDiscoverMCPBackendToolsUsesCurrentServiceAndCredential(t *testing.T) {
	const apiKey = "private-upstream-key"
	upstream := mcp.NewServer(&mcp.Implementation{Name: "mcp-test", Version: "1"}, &mcp.ServerOptions{
		PageSize:                  1,
		SupportedProtocolVersions: []string{mcpprotocol.Version},
	})
	for _, name := range []string{"search_docs", "read_doc", apiKey} {
		mcp.AddTool(upstream, &mcp.Tool{Name: name}, func(context.Context, *mcp.CallToolRequest, struct{}) (*mcp.CallToolResult, any, error) {
			t.Error("discovery executed a tool")
			return &mcp.CallToolResult{}, nil, nil
		})
	}

	mcpHandler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return upstream }, &mcp.StreamableHTTPOptions{
		Stateless: true,
	})
	for _, tt := range []struct {
		name           string
		path           string
		policy         *gatewayv1alpha1.UpstreamSecurityPolicy
		backendName    string
		namespace      string
		wantAuth       string
		wantCustom     string
		wantStatus     int
		wantReason     string
		wantCalls      int32
		contextTimeout time.Duration
		canceled       bool
	}{
		{name: "anonymous", path: "/mcp", wantStatus: http.StatusOK, wantCalls: 4},
		{name: "default bearer", path: "/tools/%2F/", policy: testSecurityPolicy("cred-1"), wantAuth: "Bearer " + apiKey, wantStatus: http.StatusOK, wantCalls: 4},
		{name: "custom header and prefix", path: "/tools/%2F/", policy: customDiscoveryPolicy("X-API-Key", "Token "), wantCustom: "Token " + apiKey, wantStatus: http.StatusOK, wantCalls: 4},
		{name: "missing credential", policy: testSecurityPolicy("missing"), wantStatus: http.StatusBadRequest, wantReason: "MCP_BACKEND_DISCOVERY_UNAVAILABLE"},
		{name: "invalid credential", policy: testSecurityPolicy("invalid"), wantStatus: http.StatusBadRequest, wantReason: "MCP_BACKEND_DISCOVERY_UNAVAILABLE"},
		{name: "reserved credential header", policy: customDiscoveryPolicy("Mcp-Method", "Token "), wantStatus: http.StatusBadRequest, wantReason: "MCP_BACKEND_DISCOVERY_UNAVAILABLE"},
		{name: "missing backend", backendName: "missing", wantStatus: http.StatusBadRequest, wantReason: "MCP_BACKEND_DISCOVERY_UNAVAILABLE"},
		{name: "backend has no endpoints", backendName: "empty", wantStatus: http.StatusBadRequest, wantReason: "MCP_BACKEND_DISCOVERY_UNAVAILABLE"},
		{name: "service in another namespace", namespace: "team-b", wantStatus: http.StatusNotFound, wantReason: "MCP_BACKEND_NOT_FOUND"},
		{name: "redirect blocked", path: "/redirect", policy: testSecurityPolicy("cred-1"), wantAuth: "Bearer " + apiKey, wantStatus: http.StatusBadGateway, wantReason: "MCP_BACKEND_DISCOVERY_FAILED", wantCalls: 1},
		{name: "upstream error redacted", path: "/fail", policy: testSecurityPolicy("cred-1"), wantAuth: "Bearer " + apiKey, wantStatus: http.StatusBadGateway, wantReason: "MCP_BACKEND_DISCOVERY_FAILED", wantCalls: 1},
		{name: "request canceled", canceled: true, wantStatus: 499, wantReason: "REQUEST_CANCELED"},
		{name: "request timed out", path: "/slow", contextTimeout: 50 * time.Millisecond, wantStatus: http.StatusGatewayTimeout, wantReason: "DEADLINE_EXCEEDED"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var calls atomic.Int32
			unblock := make(chan struct{})
			peer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				if r.Header.Get("Authorization") != tt.wantAuth || r.Header.Get("X-API-Key") != tt.wantCustom || r.Header.Get("Cookie") != "" {
					t.Error("upstream received unexpected credentials")
				}

				if r.URL.EscapedPath() != tt.path {
					t.Errorf("upstream path = %q, want %q", r.URL.EscapedPath(), tt.path)
				}

				switch r.URL.EscapedPath() {
				case "/redirect":
					http.Redirect(w, r, "/mcp", http.StatusTemporaryRedirect)
				case "/fail":
					w.WriteHeader(http.StatusInternalServerError)
					_, _ = w.Write([]byte(apiKey))
				case "/slow":
					select {
					case <-r.Context().Done():
					case <-unblock:
					}
				default:
					mcpHandler.ServeHTTP(w, r)
				}
			}))
			t.Cleanup(peer.Close)
			t.Cleanup(func() { close(unblock) })

			httpServer, client := newDiscoveryTestServer(apiKey)
			seedDiscoveryBackend(t, client, peer)
			backendName := cmp.Or(tt.backendName, "network")
			service := &gatewayv1alpha1.MCPBackend{
				ObjectMeta: metav1.ObjectMeta{Namespace: "team-a", Name: "docs"},
				Spec: gatewayv1alpha1.MCPBackendSpec{
					BackendRef:     gatewayv1alpha1.BackendReference{Name: backendName},
					SecurityPolicy: tt.policy,
				},
			}
			if tt.path != "" && tt.path != "/mcp" {
				service.Spec.Path = ptr.To(tt.path)
			}

			if _, err := client.GatewayV1alpha1().MCPBackends("team-a").Create(t.Context(), service, metav1.CreateOptions{}); err != nil {
				t.Fatalf("seed MCPBackend: %v", err)
			}

			ctx := t.Context()
			if tt.contextTimeout > 0 {
				var cancel context.CancelFunc
				ctx, cancel = context.WithTimeout(ctx, tt.contextTimeout)
				defer cancel()
			}

			if tt.canceled {
				var cancel context.CancelFunc
				ctx, cancel = context.WithCancel(ctx)
				cancel()
			}

			path := "/api/admin/v1/namespaces/" + cmp.Or(tt.namespace, "team-a") + "/mcp-backends/docs:discoverTools"
			req := httptest.NewRequestWithContext(ctx, http.MethodPost, path, strings.NewReader("{}"))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Authorization", "Bearer console-user")
			req.Header.Set("Cookie", "session=console")
			response := httptest.NewRecorder()

			httpServer.ServeHTTP(response, req)

			requireHTTPStatus(t, response, tt.wantStatus)
			if got := calls.Load(); tt.contextTimeout == 0 && got != tt.wantCalls {
				t.Errorf("upstream calls = %d, want %d", got, tt.wantCalls)
			}

			if tt.wantReason != "" {
				assertErrorReason(t, response, tt.wantReason)
				if tt.policy != nil && tt.wantStatus == http.StatusBadRequest && !strings.Contains(response.Body.String(), "上游凭据不可用") {
					t.Error("discovery did not report unavailable credential")
				}

				if strings.Contains(response.Body.String(), apiKey) {
					t.Error("discovery response exposed the upstream API key")
				}

				return
			}

			want := []string{"read_doc", "search_docs"}
			if tt.policy == nil {
				want = []string{apiKey, "read_doc", "search_docs"}
			}

			var reply adminv1.DiscoverMCPBackendToolsReply
			decodeReply(t, response, &reply)
			if diff := gocmp.Diff(want, reply.GetToolNames()); diff != "" {
				t.Errorf("tool catalog mismatch (-want +got):\n%s", diff)
			}
		})
	}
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
				Targets:   []*aidataplanev1.MCPTarget{{ToolPrefix: "target-0", Resolution: &aidataplanev1.MCPTarget_Unavailable{Unavailable: &emptypb.Empty{}}}},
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
					BackendRefs:    []gateway.MCPBackendReference{{Name: "docs", ToolPrefix: "docs"}},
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
