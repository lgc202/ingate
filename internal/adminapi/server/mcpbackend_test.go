package server_test

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"buf.build/go/protovalidate"
	"github.com/DATA-DOG/go-sqlmock"
	kratosmiddleware "github.com/go-kratos/kratos/v3/middleware"
	gocmp "github.com/google/go-cmp/cmp"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"google.golang.org/protobuf/testing/protocmp"
	"google.golang.org/protobuf/types/known/emptypb"
	"google.golang.org/protobuf/types/known/timestamppb"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	clienttesting "k8s.io/client-go/testing"
	"k8s.io/utils/ptr"

	adminv1 "github.com/lgc202/ingate/api/admin/v1"
	aidataplanev1 "github.com/lgc202/ingate/api/aidataplane/v1"
	"github.com/lgc202/ingate/internal/adminapi/handler"
	"github.com/lgc202/ingate/internal/adminapi/repository"
	"github.com/lgc202/ingate/pkg/apis/gateway"
	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
	"github.com/lgc202/ingate/pkg/apis/gateway/validation"
)

func TestMCPBackendWritesSaveInlinePolicyAndEnforceVersion(t *testing.T) {
	const root = "/api/admin/v1/namespaces/team-a/mcp-backends"
	httpServer, _, client := newTestServers()
	client.PrependReactor("create", "mcpbackends", func(action clienttesting.Action) (bool, runtime.Object, error) {
		backend := action.(clienttesting.CreateAction).GetObject().(*gatewayv1alpha1.MCPBackend)
		gatewayv1alpha1.SetDefaultsMCPBackend(backend)
		backend.ResourceVersion = "7"

		return false, nil, nil
	})

	invalid := requestResource(httpServer, http.MethodPost, root, `{"backendRef":{"name":"network"},"path":""}`)
	requireHTTPStatus(t, invalid, http.StatusBadRequest)
	if actions := client.Actions(); len(actions) != 0 {
		t.Errorf("invalid MCPBackend sent API actions %v", actions)
	}

	body := `{"displayName":"工具服务","backendRef":{"name":"network"},"securityPolicy":{"type":"APIKey","apiKey":{"secretRef":{"name":"cred-1"},"header":"Authorization","prefix":""}}}`
	response := requestResource(httpServer, http.MethodPost, root, body)

	requireHTTPStatus(t, response, http.StatusOK)
	var created adminv1.CreateMCPBackendReply
	decodeReply(t, response, &created)
	item := created.GetBackend()
	if !strings.HasPrefix(item.GetName(), "mcpbackend-") || item.GetNamespace() != "team-a" ||
		item.GetPath() != "/mcp" || item.GetVersion() != "7" || item.GetBackendRef().GetName() != "network" {
		t.Fatalf("created MCPBackend = %v, want generated ID and API Server defaults", item)
	}

	auth := item.GetSecurityPolicy().GetApiKey()
	if auth.GetSecretRef().GetName() != "cred-1" || auth.GetHeader() != "Authorization" || auth.Prefix == nil || auth.GetPrefix() != "" {
		t.Fatalf("created MCPBackend auth = %v, want credential reference and explicit empty prefix", auth)
	}

	path := root + "/" + item.GetName()
	response = requestResource(httpServer, http.MethodPut, path, `{"version":"stale","backendRef":{"name":"other"}}`)
	requireHTTPStatus(t, response, http.StatusConflict)
	assertErrorReason(t, response, "MCP_BACKEND_CONFLICT")
	stored, err := client.GatewayV1alpha1().MCPBackends("team-a").Get(t.Context(), item.GetName(), metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get after stale update: %v", err)
	}

	if stored.Spec.SecurityPolicy == nil || stored.Spec.BackendRef.Name != "network" {
		t.Errorf("stale update changed stored spec: %+v", stored.Spec)
	}

	response = requestResource(httpServer, http.MethodPut, path,
		`{"version":"7","backendRef":{"name":"other"},"path":"/tools/%2F/","securityPolicy":{"type":"APIKey","apiKey":{"secretRef":{"name":"rotated-key"},"header":"X-API-Key","prefix":"Token "}}}`)
	requireHTTPStatus(t, response, http.StatusOK)
	var authenticated adminv1.UpdateMCPBackendReply
	decodeReply(t, response, &authenticated)
	if auth := authenticated.GetBackend().GetSecurityPolicy().GetApiKey(); auth.GetSecretRef().GetName() != "rotated-key" ||
		auth.GetHeader() != "X-API-Key" || auth.GetPrefix() != "Token " {
		t.Errorf("updated security policy = %v, want rotated-key in X-API-Key", auth)
	}

	response = requestResource(httpServer, http.MethodPut, path, `{"version":"7","backendRef":{"name":"other"},"path":"/tools/%2F/"}`)
	requireHTTPStatus(t, response, http.StatusOK)
	var updated adminv1.UpdateMCPBackendReply
	decodeReply(t, response, &updated)
	if got := updated.GetBackend(); got.GetName() != item.GetName() || got.GetDisplayName() != "" ||
		got.GetPath() != "/tools/%2F/" || got.GetBackendRef().GetName() != "other" || got.GetSecurityPolicy() != nil {
		t.Errorf("updated MCPBackend = %v, want changed network and path and cleared policy", got)
	}

	stored, err = client.GatewayV1alpha1().MCPBackends("team-a").Get(t.Context(), item.GetName(), metav1.GetOptions{})
	if err != nil || stored.Spec.SecurityPolicy != nil {
		t.Fatalf("get after update = %v, %v, want policy cleared", stored, err)
	}

	response = requestResource(httpServer, http.MethodDelete, path, "")
	requireHTTPStatus(t, response, http.StatusOK)
	if _, err := client.GatewayV1alpha1().MCPBackends("team-a").Get(t.Context(), item.GetName(), metav1.GetOptions{}); !apierrors.IsNotFound(err) {
		t.Errorf("get deleted MCPBackend error = %v, want NotFound", err)
	}

	response = requestResource(httpServer, http.MethodDelete, path, "")
	requireHTTPStatus(t, response, http.StatusNotFound)
	assertErrorReason(t, response, "MCP_BACKEND_NOT_FOUND")
}

func TestMCPBackendGetAndListWithSummary(t *testing.T) {
	const root = "/api/admin/v1/namespaces/team-a/mcp-backends"
	store, mock := newQueryTestStore(t)
	metadata := summaryCredentialMetadata()
	credentials := repository.NewCredential(nil, metadata)
	allow := func(next kratosmiddleware.Handler) kratosmiddleware.Handler { return next }
	httpServer, _, client := newTestServersWithUpstreamCredentials(allow, store, handler.NewNamespace(nil), handler.NewCredential(nil), nil, credentials)

	service := &gatewayv1alpha1.MCPBackend{
		ObjectMeta: metav1.ObjectMeta{Namespace: "team-a", Name: "docs", Generation: 2, ResourceVersion: "11"},
		Spec:       gatewayv1alpha1.MCPBackendSpec{SecurityPolicy: testSecurityPolicy("cred-1")},
		Status: gatewayv1alpha1.MCPBackendStatus{
			Conditions: []metav1.Condition{{
				Type: "ResolvedRefs", Status: metav1.ConditionFalse, ObservedGeneration: 2, Reason: "BackendNotFound",
			}},
		},
	}
	if _, err := client.GatewayV1alpha1().MCPBackends("team-a").Create(t.Context(), service, metav1.CreateOptions{}); err != nil {
		t.Fatalf("seed MCPBackend: %v", err)
	}

	client.ClearActions()
	createdAt := time.Date(2026, 10, 12, 1, 2, 3, 0, time.UTC)
	const policy = `{"type":"APIKey","apiKey":{"secretName":"cred-1"}}`
	columns := []string{"namespace", "name", "display_name", "backend_name", "path", "security_policy", "version", "created_at"}
	mock.ExpectQuery("FROM `mcpbackends` WHERE namespace = \\? AND name =").WithArgs("team-a", "docs", 1).
		WillReturnRows(sqlmock.NewRows(columns).AddRow("team-a", "docs", "工具服务", "network", "/mcp/", policy, "10", createdAt))

	response := requestResource(httpServer, http.MethodGet, root+"/docs", "")
	requireHTTPStatus(t, response, http.StatusOK)
	var getReply adminv1.GetMCPBackendReply
	decodeReply(t, response, &getReply)
	if got := getReply.GetBackend(); got.GetPath() != "/mcp/" || got.GetVersion() != "10" ||
		got.GetSecurityPolicy().GetApiKey().GetSecretRef().GetName() != "cred-1" ||
		got.GetCredentialSummary() != nil || got.GetBackend() != nil {
		t.Errorf("MCPBackend query = %v, want projected path, version and policy without summaries", got)
	}

	if got := client.Actions(); len(got) != 0 {
		t.Errorf("GET without summary sent API actions %v", got)
	}

	const filter = "display_name LIKE ? ESCAPE '!'"
	mock.ExpectBegin()
	mock.ExpectQuery(regexp.QuoteMeta("SELECT count(*) FROM `mcpbackends` WHERE namespace = ? AND "+filter)).
		WithArgs("team-a", "%工具%").WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(2))
	mock.ExpectQuery(regexp.QuoteMeta("SELECT * FROM `mcpbackends` WHERE namespace = ? AND "+filter+" ORDER BY name LIMIT ?")).
		WithArgs("team-a", "%工具%", 50).WillReturnRows(sqlmock.NewRows(columns).
		AddRow("team-a", "docs", "工具服务", "network", "/mcp/", policy, "10", createdAt).
		AddRow("team-a", "other", "工具服务", "network", "/mcp/", policy, "11", createdAt))
	mock.ExpectCommit()

	mock.ExpectBegin()
	mock.ExpectQuery(regexp.QuoteMeta("SELECT * FROM `backends` WHERE namespace = ? AND name IN (?) ORDER BY name")).
		WithArgs("team-a", "network").
		WillReturnRows(sqlmock.NewRows([]string{"id", "namespace", "name", "display_name", "version", "created_at"}).
			AddRow(7, "team-a", "network", "网络后端", "4", createdAt))
	mock.ExpectQuery(regexp.QuoteMeta("SELECT * FROM `backend_endpoints` WHERE backend_id IN (?) ORDER BY backend_id, address, port")).
		WithArgs(7).WillReturnRows(sqlmock.NewRows([]string{"id", "backend_id", "address", "port", "weight"}).AddRow(1, 7, "mcp.example.test", 443, 1))
	mock.ExpectCommit()

	response = requestResource(httpServer, http.MethodGet, root+"?includeSummary=true&displayName=%E5%B7%A5%E5%85%B7", "")
	requireHTTPStatus(t, response, http.StatusOK)
	var listReply adminv1.ListMCPBackendsReply
	decodeReply(t, response, &listReply)
	if listReply.GetTotalCount() != 2 || len(listReply.GetBackends()) != 2 {
		t.Fatalf("list response = %v, want two filtered MCPBackends", &listReply)
	}

	first := listReply.GetBackends()[0]
	wantSummary := &adminv1.UpstreamCredentialSummary{CredentialName: "cred-1", CredentialDisplayName: "DeepSeek Key", Status: "RESOLVED"}
	if diff := gocmp.Diff(wantSummary, first.GetCredentialSummary(), protocmp.Transform()); diff != "" {
		t.Errorf("credential summary mismatch (-want +got):\n%s", diff)
	}

	if network := first.GetBackend(); network.GetName() != "network" || len(network.GetEndpoints()) != 1 ||
		network.GetEndpoints()[0].GetAddress() != "mcp.example.test" {
		t.Errorf("network summary = %v, want network with configured endpoint", network)
	}

	second := listReply.GetBackends()[1].GetCredentialSummary()
	if second.GetCredentialName() != "cred-1" || second.GetCredentialDisplayName() != "DeepSeek Key" || second.GetStatus() != "PENDING" {
		t.Errorf("ListMCPBackends(other).credentialSummary = %v, want pending DeepSeek Key", second)
	}

	assertSingleNamespaceList(t, client.Actions(), "mcpbackends")
	assertSingleNamespaceList(t, metadata.Actions(), "secrets")
}

func TestDiscoverMCPBackendToolsUsesCurrentServiceAndCredential(t *testing.T) {
	const apiKey = "private-upstream-key"
	upstream := mcp.NewServer(&mcp.Implementation{Name: "mcp-test", Version: "1"}, &mcp.ServerOptions{
		PageSize:                  1,
		SupportedProtocolVersions: []string{"2026-07-28"},
	})
	for _, name := range []string{"search_docs", "read_doc", "write_doc"} {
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

			want := []string{"read_doc", "search_docs", "write_doc"}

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
