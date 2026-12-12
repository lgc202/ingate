package server_test

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	kratoserrors "github.com/go-kratos/kratos/v3/errors"
	kratosmiddleware "github.com/go-kratos/kratos/v3/middleware"
	kratoshttp "github.com/go-kratos/kratos/v3/transport/http"
	"github.com/google/go-cmp/cmp"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/testing/protocmp"
	"google.golang.org/protobuf/types/known/timestamppb"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	corefake "k8s.io/client-go/kubernetes/fake"
	metadatafake "k8s.io/client-go/metadata/fake"
	clienttesting "k8s.io/client-go/testing"
	"k8s.io/utils/ptr"

	adminv1 "github.com/lgc202/ingate/api/admin/v1"
	"github.com/lgc202/ingate/internal/adminapi/handler"
	"github.com/lgc202/ingate/internal/adminapi/repository"
	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
	clientfake "github.com/lgc202/ingate/pkg/generated/clientset/versioned/fake"
)

func TestCreateAIBackendReturnsSavedState(t *testing.T) {
	httpServer, _, client := newTestServers()
	createdAt := time.Date(2026, 10, 12, 1, 2, 3, 0, time.UTC)
	client.PrependReactor("create", "aibackends", func(action clienttesting.Action) (bool, runtime.Object, error) {
		backend := action.(clienttesting.CreateAction).GetObject().(*gatewayv1alpha1.AIBackend).DeepCopy()
		gatewayv1alpha1.SetDefaultsAIBackend(backend)
		backend.ResourceVersion = "9"
		backend.CreationTimestamp = metav1.NewTime(createdAt)

		return true, backend, nil
	})
	server := httptest.NewServer(httpServer)
	t.Cleanup(server.Close)
	httpClient, err := kratoshttp.NewClient(t.Context(), kratoshttp.WithEndpoint(server.URL))
	if err != nil {
		t.Fatalf("http.NewClient() error = %v, want nil", err)
	}

	t.Cleanup(func() {
		if err := httpClient.Close(); err != nil {
			t.Errorf("Client.Close() error = %v, want nil", err)
		}
	})
	policy := &adminv1.UpstreamSecurityPolicy{
		Type:   "APIKey",
		ApiKey: &adminv1.UpstreamAPIKeyAuth{SecretRef: &adminv1.LocalSecretReference{Name: "cred-1"}},
	}
	clientAPI := adminv1.NewAIBackendServiceHTTPClient(httpClient)
	reply, err := clientAPI.CreateAIBackend(t.Context(), &adminv1.CreateAIBackendRequest{
		Namespace:      "team-a",
		DisplayName:    "模型服务",
		BackendRef:     &adminv1.BackendReference{Name: "network"},
		Schema:         &adminv1.APISchema{Name: "OpenAI"},
		SecurityPolicy: policy,
	})
	if err != nil {
		t.Fatalf("CreateAIBackend(saved state HTTP round trip) error = %v, want nil", err)
	}

	name := reply.GetBackend().GetName()
	if !strings.HasPrefix(name, "aibackend-") {
		t.Errorf("CreateAIBackend().name = %q, want generated aibackend ID", name)
	}

	wantPolicy := proto.CloneOf(policy)
	wantPolicy.ApiKey.Header = "Authorization"
	wantPolicy.ApiKey.Prefix = new("Bearer ")
	want := &adminv1.AIBackend{
		Namespace:      "team-a",
		Name:           name,
		DisplayName:    "模型服务",
		BackendRef:     &adminv1.BackendReference{Name: "network"},
		Schema:         &adminv1.APISchema{Name: "OpenAI", Prefix: "/v1"},
		CreateTime:     timestamppb.New(createdAt),
		Version:        "9",
		SecurityPolicy: wantPolicy,
	}
	if diff := cmp.Diff(want, reply.GetBackend(), protocmp.Transform()); diff != "" {
		t.Errorf("CreateAIBackend(saved state) mismatch (-want +got):\n%s", diff)
	}
}

func TestAIBackendUpdateAndDeleteHTTP(t *testing.T) {
	seed := &gatewayv1alpha1.AIBackend{
		ObjectMeta: metav1.ObjectMeta{
			Namespace:       "team-a",
			Name:            "models",
			UID:             types.UID("model-instance"),
			ResourceVersion: "7",
			Labels:          map[string]string{"team": "core"},
			Finalizers:      []string{"gateway.ingate.io/cleanup"},
		},
		Spec: gatewayv1alpha1.AIBackendSpec{
			DisplayName:    "旧名称",
			BackendRef:     gatewayv1alpha1.BackendReference{Name: "network"},
			Schema:         gatewayv1alpha1.APISchema{Name: gatewayv1alpha1.APISchemaOpenAI, Prefix: "/v1"},
			SecurityPolicy: testSecurityPolicy("old-key"),
		},
		Status: gatewayv1alpha1.AIBackendStatus{Conditions: []metav1.Condition{{Type: "Accepted", Status: metav1.ConditionTrue}}},
	}
	httpServer, client := crudTestServer(t, seed)
	stale := `{"version":"stale","backendRef":{"name":"other-network"},"schema":{"name":"OpenAI","prefix":"/compat/v1"}}`
	response := requestResource(httpServer, http.MethodPut, "/api/admin/v1/namespaces/team-a/ai-backends/models", stale)
	requireHTTPStatus(t, response, http.StatusConflict)
	stored, err := client.GatewayV1alpha1().AIBackends("team-a").Get(t.Context(), "models", metav1.GetOptions{})
	if err != nil {
		t.Fatalf("Get(AIBackend after stale update) error = %v, want nil", err)
	}

	if diff := cmp.Diff(seed, stored); diff != "" {
		t.Errorf("UpdateAIBackend(stale) changed state (-want +got):\n%s", diff)
	}

	body := `{"version":"7","backendRef":{"name":"other-network"},"schema":{"name":"OpenAI","prefix":"/compat/v1"},"securityPolicy":{"type":"APIKey","apiKey":{"secretRef":{"name":"cred-1"},"header":"X-API-Key","prefix":"Token "}}}`
	response = requestResource(httpServer, http.MethodPut, "/api/admin/v1/namespaces/team-a/ai-backends/models", body)
	requireHTTPStatus(t, response, http.StatusOK)
	var reply adminv1.UpdateAIBackendReply
	decodeReply(t, response, &reply)
	stored, err = client.GatewayV1alpha1().AIBackends("team-a").Get(t.Context(), "models", metav1.GetOptions{})
	if err != nil {
		t.Fatalf("Get(updated AIBackend) error = %v, want nil", err)
	}

	want := seed.DeepCopy()
	want.Spec = gatewayv1alpha1.AIBackendSpec{
		BackendRef:     gatewayv1alpha1.BackendReference{Name: "other-network"},
		Schema:         gatewayv1alpha1.APISchema{Name: gatewayv1alpha1.APISchemaOpenAI, Prefix: "/compat/v1"},
		SecurityPolicy: customDiscoveryPolicy("X-API-Key", "Token "),
	}
	if diff := cmp.Diff(want, stored); diff != "" {
		t.Errorf("UpdateAIBackend(full spec, metadata/status preserved) mismatch (-want +got):\n%s", diff)
	}

	if got := reply.GetBackend(); got.GetDisplayName() != "" || got.GetBackendRef().GetName() != "other-network" || got.GetSchema().GetPrefix() != "/compat/v1" {
		t.Errorf("UpdateAIBackend().backend = %v, want cleared display name and changed reference/prefix", got)
	}

	if auth := reply.GetBackend().GetSecurityPolicy().GetApiKey(); auth.GetSecretRef().GetName() != "cred-1" ||
		auth.GetHeader() != "X-API-Key" || auth.GetPrefix() != "Token " {
		t.Errorf("updated security policy = %v, want cred-1 in X-API-Key", auth)
	}

	response = requestResource(httpServer, http.MethodPut, "/api/admin/v1/namespaces/team-a/ai-backends/models",
		`{"version":"7","backendRef":{"name":"other-network"},"schema":{"name":"OpenAI","prefix":"/compat/v1"}}`)
	requireHTTPStatus(t, response, http.StatusOK)
	var cleared adminv1.UpdateAIBackendReply
	decodeReply(t, response, &cleared)
	if cleared.GetBackend().GetSecurityPolicy() != nil {
		t.Errorf("PUT without a policy did not clear authentication: %v", cleared.GetBackend())
	}

	response = requestResource(httpServer, http.MethodDelete, "/api/admin/v1/namespaces/team-a/ai-backends/models", "")
	requireHTTPStatus(t, response, http.StatusOK)
	if _, err := client.GatewayV1alpha1().AIBackends("team-a").Get(t.Context(), "models", metav1.GetOptions{}); !apierrors.IsNotFound(err) {
		t.Errorf("Get(deleted AIBackend) error = %v, want NotFound", err)
	}

	response = requestResource(httpServer, http.MethodDelete, "/api/admin/v1/namespaces/team-a/ai-backends/models", "")
	requireHTTPStatus(t, response, http.StatusNotFound)
}

func TestAIBackendRequestValidationHTTP(t *testing.T) {
	for _, tt := range []struct {
		name string
		body string
	}{
		{name: "missing fields", body: `{}`},
		{name: "missing reference", body: `{"schema":{"name":"OpenAI"}}`},
		{name: "empty reference", body: `{"backendRef":{},"schema":{"name":"OpenAI"}}`},
		{name: "missing schema", body: `{"backendRef":{"name":"network"}}`},
		{name: "unsupported schema", body: `{"backendRef":{"name":"network"},"schema":{"name":"Anthropic"}}`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			httpServer, _, client := newTestServers()
			response := requestResource(httpServer, http.MethodPost, "/api/admin/v1/namespaces/team-a/ai-backends", tt.body)
			requireHTTPStatus(t, response, http.StatusBadRequest)
			if actions := client.Actions(); len(actions) != 0 {
				t.Errorf("CreateAIBackend(%s) API actions = %v, want none", tt.name, actions)
			}
		})
	}
}

func TestAIBackendAuthenticationHTTP(t *testing.T) {
	calls := 0
	deny := func(kratosmiddleware.Handler) kratosmiddleware.Handler {
		return func(context.Context, any) (any, error) {
			calls++
			return nil, kratoserrors.Unauthorized("UNAUTHENTICATED", "未登录")
		}
	}
	httpServer, _, client := newTestServersWithAuthentication(deny)
	for _, tt := range []struct {
		method string
		path   string
		body   string
	}{
		{method: http.MethodPost, path: "/api/admin/v1/namespaces/team-a/ai-backends", body: `{}`},
		{method: http.MethodGet, path: "/api/admin/v1/namespaces/team-a/ai-backends/models"},
		{method: http.MethodGet, path: "/api/admin/v1/namespaces/team-a/ai-backends"},
		{method: http.MethodPut, path: "/api/admin/v1/namespaces/team-a/ai-backends/models", body: `{}`},
		{method: http.MethodDelete, path: "/api/admin/v1/namespaces/team-a/ai-backends/models"},
	} {
		response := requestResource(httpServer, tt.method, tt.path, tt.body)
		requireHTTPStatus(t, response, http.StatusUnauthorized)
	}

	if calls != 5 || len(client.Actions()) != 0 {
		t.Errorf("AIBackend unauthenticated requests = %d auth calls and %v API actions, want 5 and none", calls, client.Actions())
	}
}

func TestAIBackendQueryHTTP(t *testing.T) {
	httpServer, client, query := newQueryTestServer(t)
	createdAt := time.Date(2026, 10, 12, 1, 2, 3, 0, time.UTC)
	columns := []string{"namespace", "name", "display_name", "backend_name", "schema_name", "schema_prefix", "version", "created_at"}
	query.ExpectQuery("FROM `aibackends` WHERE namespace = \\? AND name =").WithArgs("team-a", "models", 1).
		WillReturnRows(sqlmock.NewRows(columns).AddRow("team-a", "models", "模型服务", "network", "OpenAI", "/v1", "9", createdAt))
	response := requestResource(httpServer, http.MethodGet, "/api/admin/v1/namespaces/team-a/ai-backends/models", "")
	requireHTTPStatus(t, response, http.StatusOK)
	var getReply adminv1.GetAIBackendReply
	decodeReply(t, response, &getReply)
	want := &adminv1.AIBackend{
		Namespace:   "team-a",
		Name:        "models",
		DisplayName: "模型服务",
		BackendRef:  &adminv1.BackendReference{Name: "network"},
		Schema:      &adminv1.APISchema{Name: "OpenAI", Prefix: "/v1"},
		CreateTime:  timestamppb.New(createdAt),
		Version:     "9",
	}
	if diff := cmp.Diff(want, getReply.GetBackend(), protocmp.Transform()); diff != "" {
		t.Errorf("GetAIBackend(models) mismatch (-want +got):\n%s", diff)
	}

	query.ExpectBegin()
	query.ExpectQuery(regexp.QuoteMeta("SELECT count(*) FROM `aibackends` WHERE namespace = ?")).WithArgs("team-a").
		WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(1))
	query.ExpectQuery("FROM `aibackends` WHERE namespace = \\? ORDER BY name LIMIT").WithArgs("team-a", 50).
		WillReturnRows(sqlmock.NewRows(columns).AddRow("team-a", "models", "模型服务", "network", "OpenAI", "/v1", "9", createdAt))
	query.ExpectCommit()
	response = requestResource(httpServer, http.MethodGet, "/api/admin/v1/namespaces/team-a/ai-backends", "")
	requireHTTPStatus(t, response, http.StatusOK)
	var listReply adminv1.ListAIBackendsReply
	decodeReply(t, response, &listReply)
	if diff := cmp.Diff(&adminv1.ListAIBackendsReply{Backends: []*adminv1.AIBackend{want}, TotalCount: 1}, &listReply, protocmp.Transform()); diff != "" {
		t.Errorf("ListAIBackends(default page) mismatch (-want +got):\n%s", diff)
	}

	query.ExpectQuery("FROM `aibackends` WHERE namespace = \\? AND name =").WithArgs("team-a", "missing", 1).
		WillReturnRows(sqlmock.NewRows(columns))
	response = requestResource(httpServer, http.MethodGet, "/api/admin/v1/namespaces/team-a/ai-backends/missing", "")
	requireHTTPStatus(t, response, http.StatusNotFound)
	if actions := client.Actions(); len(actions) != 0 {
		t.Errorf("Get/ListAIBackends() API actions = %v, want query model only", actions)
	}
}

func TestAIBackendIncludeSummaryHTTP(t *testing.T) {
	store, mock := newQueryTestStore(t)
	metadata := summaryCredentialMetadata()
	credentials := repository.NewCredential(nil, metadata)
	allow := func(next kratosmiddleware.Handler) kratosmiddleware.Handler { return next }
	httpServer, _, client := newTestServersWithUpstreamCredentials(allow, store, handler.NewNamespace(nil), handler.NewCredential(nil), nil, credentials)

	createdAt := time.Date(2026, 10, 12, 1, 2, 3, 0, time.UTC)
	service := &gatewayv1alpha1.AIBackend{
		ObjectMeta: metav1.ObjectMeta{Namespace: "team-a", Name: "models-a", Generation: 2, ResourceVersion: "5"},
		Spec: gatewayv1alpha1.AIBackendSpec{
			SecurityPolicy: testSecurityPolicy("cred-1"),
		},
		Status: gatewayv1alpha1.AIBackendStatus{
			Conditions: []metav1.Condition{{Type: "ResolvedRefs", Status: metav1.ConditionTrue, ObservedGeneration: 2}},
		},
	}
	if _, err := client.GatewayV1alpha1().AIBackends("team-a").Create(t.Context(), service, metav1.CreateOptions{}); err != nil {
		t.Fatalf("seed AIBackend: %v", err)
	}

	client.ClearActions()

	aiColumns := []string{"namespace", "name", "display_name", "backend_name", "schema_name", "schema_prefix", "security_policy", "version", "created_at"}
	mock.ExpectBegin()
	mock.ExpectQuery(regexp.QuoteMeta("SELECT count(*) FROM `aibackends` WHERE namespace = ?")).
		WithArgs("team-a").WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(3))
	mock.ExpectQuery("FROM `aibackends` WHERE namespace = \\? ORDER BY name LIMIT").
		WithArgs("team-a", 50).
		WillReturnRows(sqlmock.NewRows(aiColumns).
			AddRow("team-a", "models-a", "DeepSeek", "net-a", "OpenAI", "/", `{"type":"APIKey","apiKey":{"secretName":"cred-1"}}`, "9", createdAt).
			AddRow("team-a", "models-b", "无凭据服务", "missing-net", "OpenAI", "/v1", nil, "10", createdAt).
			AddRow("team-a", "models-c", "待观测", "missing-net", "OpenAI", "/v1", `{"type":"APIKey","apiKey":{"secretName":"missing"}}`, "11", createdAt))
	mock.ExpectCommit()

	mock.ExpectBegin()
	mock.ExpectQuery(regexp.QuoteMeta("SELECT * FROM `backends` WHERE namespace = ? AND name IN (?,?) ORDER BY name")).
		WithArgs("team-a", "missing-net", "net-a").
		WillReturnRows(sqlmock.NewRows([]string{"id", "namespace", "name", "display_name", "tls", "version", "created_at"}).
			AddRow(7, "team-a", "net-a", "DeepSeek Net", `{"sni":"api.deepseek.com","wellKnownCACertificates":"System"}`, "4", createdAt))
	mock.ExpectQuery(regexp.QuoteMeta("SELECT * FROM `backend_endpoints` WHERE backend_id IN (?) ORDER BY backend_id, address, port")).
		WithArgs(7).
		WillReturnRows(sqlmock.NewRows([]string{"id", "backend_id", "address", "port", "weight"}).
			AddRow(1, 7, "api.deepseek.com", 443, 1))
	mock.ExpectCommit()

	response := requestResource(httpServer, http.MethodGet, "/api/admin/v1/namespaces/team-a/ai-backends?includeSummary=true", "")
	requireHTTPStatus(t, response, http.StatusOK)

	var listReply adminv1.ListAIBackendsReply
	decodeReply(t, response, &listReply)
	if len(listReply.GetBackends()) != 3 {
		t.Fatalf("ListAIBackends(includeSummary) count = %d, want 3", len(listReply.GetBackends()))
	}

	first := listReply.GetBackends()[0]
	if first.GetBackend().GetName() != "net-a" ||
		len(first.GetBackend().GetEndpoints()) != 1 ||
		first.GetBackend().GetEndpoints()[0].GetAddress() != "api.deepseek.com" ||
		first.GetBackend().GetTls().GetSni() != "api.deepseek.com" {
		t.Errorf("ListAIBackends(models-a).backend = %v, want net-a with TLS endpoint", first.GetBackend())
	}

	summary := first.GetCredentialSummary()
	if summary.GetCredentialName() != "cred-1" ||
		summary.GetCredentialDisplayName() != "DeepSeek Key" ||
		summary.GetStatus() != "RESOLVED" {
		t.Errorf("ListAIBackends(models-a).credentialSummary = %v, want RESOLVED DeepSeek Key", summary)
	}

	second := listReply.GetBackends()[1]
	if second.GetBackend() != nil || second.GetCredentialSummary() != nil {
		t.Errorf("ListAIBackends(models-b) = (backend=%v, summary=%v), want both nil", second.GetBackend(), second.GetCredentialSummary())
	}

	third := listReply.GetBackends()[2].GetCredentialSummary()
	if third.GetCredentialName() != "missing" || third.GetCredentialDisplayName() != "" || third.GetStatus() != "PENDING" {
		t.Errorf("ListAIBackends(models-c).credentialSummary = %v, want pending missing reference", third)
	}

	assertSingleNamespaceList(t, client.Actions(), "aibackends")
	assertSingleNamespaceList(t, metadata.Actions(), "secrets")
}

func summaryCredentialMetadata() *metadatafake.FakeMetadataClient {
	object := &metav1.PartialObjectMetadata{ObjectMeta: metav1.ObjectMeta{
		Namespace: "team-a", Name: "cred-1", ResourceVersion: "3",
		Labels:      map[string]string{repository.CredentialTypeLabel: repository.CredentialTypeAPIKey},
		Annotations: map[string]string{repository.CredentialDisplayNameAnnotation: "DeepSeek Key"},
	}}
	meta := metadatafake.NewSimpleMetadataClient(runtime.NewScheme())
	meta.PrependReactor("get", "secrets", func(action clienttesting.Action) (bool, runtime.Object, error) {
		get := action.(clienttesting.GetAction)
		if get.GetNamespace() != object.Namespace || get.GetName() != object.Name {
			return false, nil, nil
		}

		return true, object.DeepCopy(), nil
	})
	meta.PrependReactor("list", "secrets", func(clienttesting.Action) (bool, runtime.Object, error) {
		return true, &metav1.List{Items: []runtime.RawExtension{{Object: object.DeepCopy()}}}, nil
	})

	return meta
}

func assertSingleNamespaceList(t *testing.T, actions []clienttesting.Action, resource string) {
	t.Helper()

	if len(actions) != 1 || !actions[0].Matches("list", resource) || actions[0].GetNamespace() != "team-a" {
		t.Errorf("API calls for %s = %v, want one namespace list and zero item reads", resource, actions)
	}
}

func testSecurityPolicy(secretName string) *gatewayv1alpha1.UpstreamSecurityPolicy {
	return &gatewayv1alpha1.UpstreamSecurityPolicy{
		Type: gatewayv1alpha1.UpstreamSecurityPolicyTypeAPIKey,
		APIKey: &gatewayv1alpha1.UpstreamAPIKeyAuth{
			SecretRef: gatewayv1alpha1.LocalSecretReference{Name: secretName},
		},
	}
}

func TestAIBackendGRPC(t *testing.T) {
	connection, backend := newTestGRPCConnection(t)
	client := adminv1.NewAIBackendServiceClient(connection)
	if _, err := client.CreateAIBackend(t.Context(), &adminv1.CreateAIBackendRequest{Namespace: "team-a"}); status.Code(err) != codes.InvalidArgument {
		t.Errorf("CreateAIBackend(empty) error = %v, want InvalidArgument", err)
	}

	if actions := backend.Actions(); len(actions) != 0 {
		t.Errorf("CreateAIBackend(empty) API actions = %v, want none", actions)
	}

	request := &adminv1.CreateAIBackendRequest{
		Namespace:   "team-a",
		DisplayName: "模型服务",
		BackendRef:  &adminv1.BackendReference{Name: "network"},
		Schema:      &adminv1.APISchema{Name: "OpenAI", Prefix: "/v1"},
	}
	first, err := client.CreateAIBackend(t.Context(), request)
	if err != nil {
		t.Fatalf("CreateAIBackend(first) error = %v, want nil", err)
	}

	second, err := client.CreateAIBackend(t.Context(), request)
	if err != nil {
		t.Fatalf("CreateAIBackend(duplicate display name) error = %v, want nil", err)
	}

	if first.GetBackend().GetName() == second.GetBackend().GetName() || second.GetBackend().GetDisplayName() != "模型服务" {
		t.Errorf("CreateAIBackend(duplicate display name) = %v, want distinct ID and same display name", second)
	}

	resource := schema.GroupResource{Group: gatewayv1alpha1.GroupName, Resource: "aibackends"}
	storageErr := apierrors.NewAlreadyExists(resource, "generated-id")
	backend.PrependReactor("create", "aibackends", func(clienttesting.Action) (bool, runtime.Object, error) {
		return true, nil, storageErr
	})
	if _, err := client.CreateAIBackend(t.Context(), request); status.Code(err) != codes.Aborted || kratoserrors.Reason(err) != "AI_BACKEND_ALREADY_EXISTS" {
		t.Errorf("CreateAIBackend(identity conflict) error = %v, want Aborted/AI_BACKEND_ALREADY_EXISTS", err)
	}

	backend.PrependReactor("create", "aibackends", func(clienttesting.Action) (bool, runtime.Object, error) {
		return true, nil, errors.New("private storage failure")
	})
	if _, err := client.CreateAIBackend(t.Context(), request); status.Code(err) != codes.Internal || status.Convert(err).Message() != "服务器内部错误" {
		t.Errorf("CreateAIBackend(storage failure) error = %v, want Internal with safe public message", err)
	}
}

func TestDiscoverAIBackendModelsUsesInlineAuthentication(t *testing.T) {
	const apiKey = "models-upstream-secret"
	const path = "/api/admin/v1/namespaces/team-a/ai-backends/models:discoverModels"
	for _, tt := range []struct {
		name       string
		policy     *gatewayv1alpha1.UpstreamSecurityPolicy
		wantBearer string
		wantCustom string
		wantStatus int
	}{
		{name: "default bearer", policy: testSecurityPolicy("cred-1"), wantBearer: "Bearer " + apiKey, wantStatus: http.StatusOK},
		{name: "custom", policy: customDiscoveryPolicy("X-API-Key", "Token "), wantCustom: "Token " + apiKey, wantStatus: http.StatusOK},
		{name: "empty prefix", policy: customDiscoveryPolicy("Authorization", ""), wantBearer: apiKey, wantStatus: http.StatusOK},
		{name: "missing credential", policy: testSecurityPolicy("missing"), wantStatus: http.StatusBadGateway},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var calls atomic.Int32
			peer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				calls.Add(1)
				if req.Method != http.MethodGet || req.URL.Path != "/compat/models" {
					t.Errorf("upstream request = %s %s, want GET /compat/models", req.Method, req.URL.Path)
				}

				if req.Header.Get("Authorization") != tt.wantBearer || req.Header.Get("X-API-Key") != tt.wantCustom {
					t.Error("upstream received unexpected credentials")
				}

				_, _ = w.Write([]byte(`{"data":[{"id":"chat","owned_by":"openai"}]}`))
			}))
			t.Cleanup(peer.Close)
			httpServer, client := newDiscoveryTestServer(apiKey)
			seedDiscoveryBackend(t, client, peer)
			models := &gatewayv1alpha1.AIBackend{
				ObjectMeta: metav1.ObjectMeta{Namespace: "team-a", Name: "models"},
				Spec: gatewayv1alpha1.AIBackendSpec{
					BackendRef:     gatewayv1alpha1.BackendReference{Name: "network"},
					Schema:         gatewayv1alpha1.APISchema{Name: gatewayv1alpha1.APISchemaOpenAI, Prefix: "/compat"},
					SecurityPolicy: tt.policy,
				},
			}
			if _, err := client.GatewayV1alpha1().AIBackends("team-a").Create(t.Context(), models, metav1.CreateOptions{}); err != nil {
				t.Fatalf("seed AIBackend: %v", err)
			}

			response := requestResource(httpServer, http.MethodPost, path, "{}")

			requireHTTPStatus(t, response, tt.wantStatus)
			if strings.Contains(response.Body.String(), apiKey) {
				t.Error("model discovery response exposed the API key")
			}

			if tt.wantStatus != http.StatusOK {
				assertErrorReason(t, response, "AI_BACKEND_DISCOVERY_AUTH_FAILED")
				if got := calls.Load(); got != 0 {
					t.Errorf("upstream calls with unavailable credential = %d, want 0", got)
				}

				return
			}

			var reply adminv1.DiscoverAIBackendModelsReply
			decodeReply(t, response, &reply)
			if got := reply.GetModels(); len(got) != 1 || got[0].GetId() != "chat" {
				t.Errorf("models = %v, want [chat]", got)
			}
		})
	}
}

func newDiscoveryTestServer(apiKey string) (*kratoshttp.Server, *clientfake.Clientset) {
	core := corefake.NewSimpleClientset(
		&corev1.Secret{
			ObjectMeta: metav1.ObjectMeta{
				Namespace: "team-a", Name: "cred-1",
				Labels: map[string]string{repository.CredentialTypeLabel: repository.CredentialTypeAPIKey},
			},
			Type: corev1.SecretTypeOpaque,
			Data: map[string][]byte{"apiKey": []byte(apiKey)},
		},
		&corev1.Secret{
			ObjectMeta: metav1.ObjectMeta{
				Namespace: "team-a", Name: "invalid",
				Labels: map[string]string{repository.CredentialTypeLabel: repository.CredentialTypeAPIKey},
			},
			Type: corev1.SecretTypeOpaque,
			Data: map[string][]byte{"apiKey": []byte("invalid key")},
		},
	)
	credentials := repository.NewCredential(core.CoreV1(), summaryCredentialMetadata())
	allow := func(next kratosmiddleware.Handler) kratosmiddleware.Handler { return next }
	httpServer, _, client := newTestServersWithUpstreamCredentials(allow, nil, handler.NewNamespace(nil), handler.NewCredential(nil), nil, credentials)

	return httpServer, client
}

func seedDiscoveryBackend(t *testing.T, client *clientfake.Clientset, peer *httptest.Server) {
	t.Helper()

	backends := client.GatewayV1alpha1().Backends("team-a")
	port := peer.Listener.Addr().(*net.TCPAddr).Port
	network := &gatewayv1alpha1.Backend{
		ObjectMeta: metav1.ObjectMeta{Namespace: "team-a", Name: "network"},
		Spec: gatewayv1alpha1.BackendSpec{
			Endpoints: []gatewayv1alpha1.Endpoint{{Address: "127.0.0.1", Port: int32(port), Weight: 1}},
		},
	}
	if _, err := backends.Create(t.Context(), network, metav1.CreateOptions{}); err != nil {
		t.Fatalf("seed network backend: %v", err)
	}

	empty := &gatewayv1alpha1.Backend{ObjectMeta: metav1.ObjectMeta{Namespace: "team-a", Name: "empty"}}
	if _, err := backends.Create(t.Context(), empty, metav1.CreateOptions{}); err != nil {
		t.Fatalf("seed empty backend: %v", err)
	}
}

func customDiscoveryPolicy(header, prefix string) *gatewayv1alpha1.UpstreamSecurityPolicy {
	policy := testSecurityPolicy("cred-1")
	policy.APIKey.Header = header
	policy.APIKey.Prefix = ptr.To(prefix)

	return policy
}
