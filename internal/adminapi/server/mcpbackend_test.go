package server_test

import (
	"net/http"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	kratosmiddleware "github.com/go-kratos/kratos/v3/middleware"
	"github.com/google/go-cmp/cmp"
	"google.golang.org/protobuf/testing/protocmp"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	clienttesting "k8s.io/client-go/testing"

	adminv1 "github.com/lgc202/ingate/api/admin/v1"
	"github.com/lgc202/ingate/internal/adminapi/handler"
	"github.com/lgc202/ingate/internal/adminapi/repository"
	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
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
	if diff := cmp.Diff(wantSummary, first.GetCredentialSummary(), protocmp.Transform()); diff != "" {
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
