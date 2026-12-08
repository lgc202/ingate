package server_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"

	"buf.build/go/protovalidate"
	"github.com/DATA-DOG/go-sqlmock"
	kratoserrors "github.com/go-kratos/kratos/v3/errors"
	kratosmiddleware "github.com/go-kratos/kratos/v3/middleware"
	kratoshttp "github.com/go-kratos/kratos/v3/transport/http"
	"github.com/google/go-cmp/cmp"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/testing/protocmp"
	"google.golang.org/protobuf/types/known/timestamppb"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/validation/field"
	clienttesting "k8s.io/client-go/testing"
	"k8s.io/utils/ptr"

	adminv1 "github.com/lgc202/ingate/api/admin/v1"
	"github.com/lgc202/ingate/pkg/apis/gateway"
	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
	gatewayvalidation "github.com/lgc202/ingate/pkg/apis/gateway/validation"
)

func TestCreateMCPRouteReturnsSavedStateHTTP(t *testing.T) {
	for _, tt := range []struct {
		name     string
		path     *string
		wantPath string
	}{
		{
			name:     "explicit path",
			path:     ptr.To("/tools/mcp/"),
			wantPath: "/tools/mcp/",
		},
		{
			name:     "escaped path",
			path:     ptr.To("/工具/%2F/"),
			wantPath: "/工具/%2F/",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			httpServer, _, client := newTestServers()
			createdAt := time.Date(2026, 10, 12, 1, 2, 3, 0, time.UTC)
			client.PrependReactor("create", "mcproutes", func(action clienttesting.Action) (bool, runtime.Object, error) {
				route := action.(clienttesting.CreateAction).GetObject().(*gatewayv1alpha1.MCPRoute).DeepCopy()
				if diff := cmp.Diff(tt.path, route.Spec.Path); diff != "" {
					t.Errorf("CreateMCPRoute changed entry path before API defaulting (-want +got):\n%s", diff)
				}

				wantRefs := []gatewayv1alpha1.MCPBackendReference{
					{Name: "mcp-search", ToolPrefix: "search", Tools: []string{"find"}},
					{Name: "mcp-docs", ToolPrefix: "docs", Tools: []string{"get", "find"}},
				}
				if diff := cmp.Diff(wantRefs, route.Spec.BackendRefs); diff != "" {
					t.Errorf("CreateMCPRoute sent different backend refs to API Server (-want +got):\n%s", diff)
				}

				gatewayv1alpha1.SetDefaultsMCPRoute(route)
				route.ResourceVersion = "9"
				route.CreationTimestamp = metav1.NewTime(createdAt)

				return true, route, nil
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
			request := &adminv1.CreateMCPRouteRequest{
				Namespace:   "team-a",
				DisplayName: "工具路由",
				ParentRefs: []*adminv1.ParentReference{
					{Name: "edge", SectionName: "z"},
					{Name: "edge", SectionName: "a"},
				},
				Path: tt.path,
				BackendRefs: []*adminv1.MCPBackendReference{
					{Name: "mcp-search", ToolPrefix: "search", Tools: []string{"find"}},
					{Name: "mcp-docs", ToolPrefix: "docs", Tools: []string{"get", "find"}},
				},
				Authentication: &adminv1.MCPRouteAuthentication{
					Mode:   adminv1.ClientAuthMode_CLIENT_AUTH_MODE_REQUIRED,
					Grants: []*adminv1.MCPRouteGrant{{ConsumerName: "caller", Tools: []string{"search__find"}}},
				},
			}
			reply, err := adminv1.NewMCPRouteServiceHTTPClient(httpClient).CreateMCPRoute(t.Context(), request)
			if err != nil {
				t.Fatalf("CreateMCPRoute(HTTP round trip) error = %v, want nil", err)
			}

			name := reply.GetRoute().GetName()
			if !strings.HasPrefix(name, "mcproute-") {
				t.Errorf("CreateMCPRoute().name = %q, want generated mcproute ID", name)
			}

			want := &adminv1.MCPRoute{
				Namespace:      "team-a",
				Name:           name,
				DisplayName:    request.DisplayName,
				ParentRefs:     request.ParentRefs,
				Path:           ptr.To(tt.wantPath),
				BackendRefs:    request.GetBackendRefs(),
				CreateTime:     timestamppb.New(createdAt),
				Version:        "9",
				Authentication: request.GetAuthentication(),
			}
			if diff := cmp.Diff(want, reply.GetRoute(), protocmp.Transform()); diff != "" {
				t.Errorf("CreateMCPRoute(saved paths and parents) mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

func TestMCPRouteUpdateAndDeleteHTTP(t *testing.T) {
	seed := &gatewayv1alpha1.MCPRoute{
		ObjectMeta: metav1.ObjectMeta{
			Namespace:       "team-a",
			Name:            "tools",
			UID:             types.UID("route-instance"),
			ResourceVersion: "7",
			Labels:          map[string]string{"team": "core"},
			Finalizers:      []string{"gateway.ingate.io/cleanup"},
		},
		Spec: gatewayv1alpha1.MCPRouteSpec{
			DisplayName: "旧名称",
			ParentRefs:  []gatewayv1alpha1.ParentReference{{Name: "edge", SectionName: "http"}},
			Path:        ptr.To("/old-entry"),
			BackendRefs: []gatewayv1alpha1.MCPBackendReference{{Name: "old-backend", ToolPrefix: "old-backend"}},
		},
		Status: gatewayv1alpha1.MCPRouteStatus{Parents: []gatewayv1alpha1.RouteParentStatus{{ControllerName: "gateway.ingate.io/test"}}},
	}
	httpServer, client := crudTestServer(t, seed)
	client.PrependReactor("update", "mcproutes", func(action clienttesting.Action) (bool, runtime.Object, error) {
		gatewayv1alpha1.SetDefaultsMCPRoute(action.(clienttesting.UpdateAction).GetObject().(*gatewayv1alpha1.MCPRoute))
		return false, nil, nil
	})
	stale := `{"version":"stale","parentRefs":[{"name":"other"}],"backendRefs":[{"name":"other-backend","toolPrefix":"other"}]}`
	response := requestResource(httpServer, http.MethodPut, "/api/admin/v1/namespaces/team-a/mcp-routes/tools", stale)
	requireHTTPStatus(t, response, http.StatusConflict)
	stored, err := client.GatewayV1alpha1().MCPRoutes("team-a").Get(t.Context(), "tools", metav1.GetOptions{})
	if err != nil {
		t.Fatalf("Get(MCPRoute after stale update) error = %v, want nil", err)
	}

	if diff := cmp.Diff(seed, stored); diff != "" {
		t.Errorf("UpdateMCPRoute(stale) changed state (-want +got):\n%s", diff)
	}

	body := `{"version":"7","parentRefs":[{"name":"other"}],"backendRefs":[
		{"name":"mcp-search","toolPrefix":"lookup","tools":["find"]},
		{"name":"mcp-docs","toolPrefix":"docs","tools":["get","list"]}]}`
	response = requestResource(httpServer, http.MethodPut, "/api/admin/v1/namespaces/team-a/mcp-routes/tools", body)
	requireHTTPStatus(t, response, http.StatusOK)
	stored, err = client.GatewayV1alpha1().MCPRoutes("team-a").Get(t.Context(), "tools", metav1.GetOptions{})
	if err != nil {
		t.Fatalf("Get(updated MCPRoute) error = %v, want nil", err)
	}

	want := seed.DeepCopy()
	want.Spec = gatewayv1alpha1.MCPRouteSpec{
		ParentRefs: []gatewayv1alpha1.ParentReference{{Name: "other"}},
		Path:       ptr.To("/mcp"),
		BackendRefs: []gatewayv1alpha1.MCPBackendReference{
			{Name: "mcp-search", ToolPrefix: "lookup", Tools: []string{"find"}},
			{Name: "mcp-docs", ToolPrefix: "docs", Tools: []string{"get", "list"}},
		},
	}
	if diff := cmp.Diff(want, stored); diff != "" {
		t.Errorf("UpdateMCPRoute(full PUT, metadata/status preserved) mismatch (-want +got):\n%s", diff)
	}

	var reply adminv1.UpdateMCPRouteReply
	decodeReply(t, response, &reply)
	wantReply := &adminv1.MCPRoute{
		Namespace:  "team-a",
		Name:       "tools",
		ParentRefs: []*adminv1.ParentReference{{Name: "other"}},
		Path:       ptr.To("/mcp"),
		BackendRefs: []*adminv1.MCPBackendReference{
			{Name: "mcp-search", ToolPrefix: "lookup", Tools: []string{"find"}},
			{Name: "mcp-docs", ToolPrefix: "docs", Tools: []string{"get", "list"}},
		},
		CreateTime: timestamppb.New(seed.CreationTimestamp.Time),
		Version:    "7",
	}
	if diff := cmp.Diff(wantReply, reply.GetRoute(), protocmp.Transform()); diff != "" {
		t.Errorf("UpdateMCPRoute(cleared name, reset paths) reply mismatch (-want +got):\n%s", diff)
	}

	response = requestResource(httpServer, http.MethodDelete, "/api/admin/v1/namespaces/team-a/mcp-routes/tools", "")
	requireHTTPStatus(t, response, http.StatusOK)
	if _, err := client.GatewayV1alpha1().MCPRoutes("team-a").Get(t.Context(), "tools", metav1.GetOptions{}); !apierrors.IsNotFound(err) {
		t.Errorf("Get(deleted MCPRoute) error = %v, want NotFound", err)
	}

	response = requestResource(httpServer, http.MethodDelete, "/api/admin/v1/namespaces/team-a/mcp-routes/tools", "")
	requireHTTPStatus(t, response, http.StatusNotFound)
}

func TestMCPRouteRequestValidationHTTP(t *testing.T) {
	for _, tt := range []struct {
		name string
		body string
	}{
		{name: "missing fields", body: `{}`},
		{name: "missing parent", body: `{"backendRefs":[{"name":"network","toolPrefix":"network"}]}`},
		{name: "missing backend", body: `{"parentRefs":[{"name":"edge"}]}`},
		{name: "missing backend name", body: `{"parentRefs":[{"name":"edge"}],"backendRefs":[{"toolPrefix":"network"}]}`},
		{name: "missing tool prefix", body: `{"parentRefs":[{"name":"edge"}],"backendRefs":[{"name":"network"}]}`},
		{name: "invalid tool prefix", body: `{"parentRefs":[{"name":"edge"}],"backendRefs":[{"name":"network","toolPrefix":"invalid_prefix"}]}`},
		{name: "duplicate tools", body: `{"parentRefs":[{"name":"edge"}],"backendRefs":[{"name":"network","toolPrefix":"network","tools":["search","search"]}]}`},
		{name: "empty entry path", body: `{"parentRefs":[{"name":"edge"}],"path":"","backendRefs":[{"name":"network","toolPrefix":"network"}]}`},
		{name: "removed upstream path", body: `{"parentRefs":[{"name":"edge"}],"backendRefs":[{"name":"network","toolPrefix":"network","path":""}]}`},
		{name: "grants in public mode", body: `{"parentRefs":[{"name":"edge"}],"backendRefs":[{"name":"network","toolPrefix":"network"}],"authentication":{"mode":"CLIENT_AUTH_MODE_NONE","grants":[{"consumerName":"caller"}]}}`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			httpServer, _, client := newTestServers()
			response := requestResource(httpServer, http.MethodPost, "/api/admin/v1/namespaces/team-a/mcp-routes", tt.body)
			requireHTTPStatus(t, response, http.StatusBadRequest)
			if actions := client.Actions(); len(actions) != 0 {
				t.Errorf("CreateMCPRoute(%s) API actions = %v, want none", tt.name, actions)
			}
		})
	}
}

func TestCreateMCPRouteRejectsDuplicatePrefixFromAPIServerHTTP(t *testing.T) {
	httpServer, _, client := newTestServers()
	var validationErr error
	client.PrependReactor("create", "mcproutes", func(action clienttesting.Action) (bool, runtime.Object, error) {
		route := action.(clienttesting.CreateAction).GetObject().(*gatewayv1alpha1.MCPRoute)
		var internal gateway.MCPRoute
		if err := gatewayv1alpha1.Convert_v1alpha1_MCPRoute_To_gateway_MCPRoute(route, &internal, nil); err != nil {
			return true, nil, err
		}

		errs := gatewayvalidation.ValidateMCPRoute(&internal)
		if len(errs) == 0 {
			return false, nil, nil
		}

		validationErr = apierrors.NewInvalid(gatewayv1alpha1.SchemeGroupVersion.WithKind("MCPRoute").GroupKind(), route.Name, errs)

		return true, nil, validationErr
	})
	body := `{"parentRefs":[{"name":"edge"}],"backendRefs":[
		{"name":"mcp-search","toolPrefix":"search"},
		{"name":"mcp-docs","toolPrefix":"search"}]}`

	response := requestResource(httpServer, http.MethodPost, "/api/admin/v1/namespaces/team-a/mcp-routes", body)

	requireHTTPStatus(t, response, http.StatusBadRequest)
	var reply kratoserrors.Status
	decodeReply(t, response, &reply)
	if got := reply.GetReason(); got != "MCP_ROUTE_INVALID_ARGUMENT" {
		t.Errorf("CreateMCPRoute(duplicate prefix) reason = %q, want MCP_ROUTE_INVALID_ARGUMENT", got)
	}

	if cause, found := apierrors.StatusCause(validationErr, metav1.CauseTypeFieldValueDuplicate); !found || cause.Field != "spec.backendRefs[1].toolPrefix" {
		t.Errorf("CreateMCPRoute(duplicate prefix) API Server error = %v, want FieldValueDuplicate at spec.backendRefs[1].toolPrefix", validationErr)
	}
}

func TestMCPRouteBackendRefValidationParity(t *testing.T) {
	backends := make([]gateway.MCPBackendReference, 17)
	for i := range backends {
		name := fmt.Sprintf("backend-%d", i)
		backends[i] = gateway.MCPBackendReference{Name: name, ToolPrefix: name}
	}

	for _, tt := range []struct {
		name  string
		refs  []gateway.MCPBackendReference
		valid bool
	}{
		{name: "one backend with prefix and upstream tool names", refs: []gateway.MCPBackendReference{{Name: "service", ToolPrefix: "svc", Tools: []string{"Read.page-1"}}}, valid: true},
		{name: "sixteen backends", refs: backends[:16], valid: true},
		{name: "no backend"},
		{name: "seventeen backends", refs: backends},
		{name: "single backend missing prefix", refs: []gateway.MCPBackendReference{{Name: "service"}}},
		{name: "invalid backend name", refs: []gateway.MCPBackendReference{{Name: "invalid_name", ToolPrefix: "svc"}}},
		{name: "invalid prefix", refs: []gateway.MCPBackendReference{{Name: "service", ToolPrefix: "repo.main"}}},
		{name: "oversized prefix", refs: []gateway.MCPBackendReference{{Name: "service", ToolPrefix: strings.Repeat("a", 33)}}},
		{name: "duplicate tools", refs: []gateway.MCPBackendReference{{Name: "service", ToolPrefix: "svc", Tools: []string{"search", "search"}}}},
		{name: "invalid tool", refs: []gateway.MCPBackendReference{{Name: "service", ToolPrefix: "svc", Tools: []string{"get page"}}}},
		{name: "oversized tool name", refs: []gateway.MCPBackendReference{{Name: "service", ToolPrefix: "svc", Tools: []string{strings.Repeat("a", 129)}}}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			route := &gateway.MCPRoute{
				ObjectMeta: metav1.ObjectMeta{Namespace: "team-a", Name: "tools"},
				Spec: gateway.MCPRouteSpec{
					ParentRefs:  []gateway.ParentReference{{Name: "edge"}},
					BackendRefs: tt.refs,
				},
			}
			refs := make([]*adminv1.MCPBackendReference, 0, len(tt.refs))
			for _, ref := range tt.refs {
				refs = append(refs, &adminv1.MCPBackendReference{Name: ref.Name, ToolPrefix: ref.ToolPrefix, Tools: ref.Tools})
			}

			parents := []*adminv1.ParentReference{{Name: "edge"}}
			create := &adminv1.CreateMCPRouteRequest{Namespace: "team-a", ParentRefs: parents, BackendRefs: refs}
			update := &adminv1.UpdateMCPRouteRequest{Namespace: "team-a", Name: "tools", Version: "1", ParentRefs: parents, BackendRefs: refs}

			if err := protovalidate.Validate(create); (err == nil) != tt.valid {
				t.Errorf("CreateMCPRouteRequest validation error = %v, want valid %t", err, tt.valid)
			}

			if err := protovalidate.Validate(update); (err == nil) != tt.valid {
				t.Errorf("UpdateMCPRouteRequest validation error = %v, want valid %t", err, tt.valid)
			}

			if errs := gatewayvalidation.ValidateMCPRoute(route); (len(errs) == 0) != tt.valid {
				t.Errorf("ValidateMCPRoute() errors = %v, want valid %t", errs, tt.valid)
			}
		})
	}
}

func TestMCPRouteAuthenticationHTTP(t *testing.T) {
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
		{method: http.MethodPost, path: "/api/admin/v1/namespaces/team-a/mcp-routes", body: `{}`},
		{method: http.MethodGet, path: "/api/admin/v1/namespaces/team-a/mcp-routes/tools"},
		{method: http.MethodGet, path: "/api/admin/v1/namespaces/team-a/mcp-routes"},
		{method: http.MethodPut, path: "/api/admin/v1/namespaces/team-a/mcp-routes/tools", body: `{}`},
		{method: http.MethodDelete, path: "/api/admin/v1/namespaces/team-a/mcp-routes/tools"},
	} {
		response := requestResource(httpServer, tt.method, tt.path, tt.body)
		requireHTTPStatus(t, response, http.StatusUnauthorized)
	}

	if calls != 5 || len(client.Actions()) != 0 {
		t.Errorf("MCPRoute unauthenticated requests = %d auth calls and %v API actions, want 5 and none", calls, client.Actions())
	}
}

func TestMCPRouteQueryHTTP(t *testing.T) {
	httpServer, client, query := newQueryTestServer(t)
	createdAt := time.Date(2026, 10, 12, 1, 2, 3, 0, time.UTC)
	parentsJSON := `[{"name":"edge","sectionName":"z"},{"name":"edge","sectionName":"a"}]`
	backendsJSON := `[{"name":"mcp-search","toolPrefix":"search","tools":["find"]},{"name":"mcp-docs","toolPrefix":"docs","tools":["get","find"]}]`
	columns := []string{"namespace", "name", "display_name", "parents", "path", "backend_refs", "version", "created_at"}
	query.ExpectQuery("FROM `mcproutes` WHERE namespace = \\? AND name =").WithArgs("team-a", "tools", 1).
		WillReturnRows(sqlmock.NewRows(columns).AddRow("team-a", "tools", "工具路由", parentsJSON, "/工具/%2F/", backendsJSON, "9", createdAt))

	response := requestResource(httpServer, http.MethodGet, "/api/admin/v1/namespaces/team-a/mcp-routes/tools", "")
	requireHTTPStatus(t, response, http.StatusOK)
	var getReply adminv1.GetMCPRouteReply
	decodeReply(t, response, &getReply)
	want := &adminv1.MCPRoute{
		Namespace:   "team-a",
		Name:        "tools",
		DisplayName: "工具路由",
		ParentRefs: []*adminv1.ParentReference{
			{Name: "edge", SectionName: "z"},
			{Name: "edge", SectionName: "a"},
		},
		Path: ptr.To("/工具/%2F/"),
		BackendRefs: []*adminv1.MCPBackendReference{
			{Name: "mcp-search", ToolPrefix: "search", Tools: []string{"find"}},
			{Name: "mcp-docs", ToolPrefix: "docs", Tools: []string{"get", "find"}},
		},
		CreateTime: timestamppb.New(createdAt),
		Version:    "9",
	}
	if diff := cmp.Diff(want, getReply.GetRoute(), protocmp.Transform()); diff != "" {
		t.Errorf("GetMCPRoute(tools) mismatch (-want +got):\n%s", diff)
	}

	condition := "JSON_CONTAINS(parents, JSON_OBJECT('name', ?)) AND JSON_CONTAINS(backend_refs, JSON_OBJECT('name', ?))"
	for _, tt := range []struct {
		backend string
		count   int64
	}{
		{backend: "mcp-search", count: 1},
		{backend: "mcp-docs", count: 1},
		{backend: "unrelated", count: 0},
	} {
		rows := sqlmock.NewRows(columns)
		wantReply := &adminv1.ListMCPRoutesReply{TotalCount: tt.count}
		if tt.count > 0 {
			rows.AddRow("team-a", "tools", "工具路由", parentsJSON, "/工具/%2F/", backendsJSON, "9", createdAt)
			wantReply.Routes = []*adminv1.MCPRoute{want}
		}

		query.ExpectBegin()
		query.ExpectQuery(regexp.QuoteMeta("SELECT count(*) FROM `mcproutes` WHERE namespace = ? AND "+condition)).
			WithArgs("team-a", "edge", tt.backend).WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(tt.count))
		query.ExpectQuery(regexp.QuoteMeta("SELECT * FROM `mcproutes` WHERE namespace = ? AND "+condition+" ORDER BY name LIMIT ?")).
			WithArgs("team-a", "edge", tt.backend, 50).WillReturnRows(rows)
		query.ExpectCommit()

		response = requestResource(httpServer, http.MethodGet, "/api/admin/v1/namespaces/team-a/mcp-routes?gatewayName=edge&backendName="+tt.backend, "")

		requireHTTPStatus(t, response, http.StatusOK)
		var listReply adminv1.ListMCPRoutesReply
		decodeReply(t, response, &listReply)
		if diff := cmp.Diff(wantReply, &listReply, protocmp.Transform()); diff != "" {
			t.Errorf("ListMCPRoutes(backendName=%q) mismatch (-want +got):\n%s", tt.backend, diff)
		}
	}

	query.ExpectQuery("FROM `mcproutes` WHERE namespace = \\? AND name =").WithArgs("team-a", "missing", 1).WillReturnRows(sqlmock.NewRows(columns))
	response = requestResource(httpServer, http.MethodGet, "/api/admin/v1/namespaces/team-a/mcp-routes/missing", "")
	requireHTTPStatus(t, response, http.StatusNotFound)
	if actions := client.Actions(); len(actions) != 0 {
		t.Errorf("Get/ListMCPRoutes() API actions = %v, want query model only", actions)
	}
}

func TestMCPRouteGRPC(t *testing.T) {
	connection, backend := newTestGRPCConnection(t)
	client := adminv1.NewMCPRouteServiceClient(connection)
	if _, err := client.CreateMCPRoute(t.Context(), &adminv1.CreateMCPRouteRequest{Namespace: "team-a"}); status.Code(err) != codes.InvalidArgument {
		t.Errorf("CreateMCPRoute(empty) error = %v, want InvalidArgument", err)
	}

	if actions := backend.Actions(); len(actions) != 0 {
		t.Errorf("CreateMCPRoute(empty) API actions = %v, want none", actions)
	}

	request := &adminv1.CreateMCPRouteRequest{
		Namespace:   "team-a",
		DisplayName: "工具路由",
		ParentRefs:  []*adminv1.ParentReference{{Name: "edge"}},
		BackendRefs: []*adminv1.MCPBackendReference{{Name: "network", ToolPrefix: "network"}},
	}
	first, err := client.CreateMCPRoute(t.Context(), request)
	if err != nil {
		t.Fatalf("CreateMCPRoute(first) error = %v, want nil", err)
	}

	second, err := client.CreateMCPRoute(t.Context(), request)
	if err != nil {
		t.Fatalf("CreateMCPRoute(duplicate display name) error = %v, want nil", err)
	}

	if first.GetRoute().GetName() == second.GetRoute().GetName() || second.GetRoute().GetDisplayName() != "工具路由" {
		t.Errorf("CreateMCPRoute(duplicate display name) = %v, want distinct ID and same display name", second)
	}

	resource := gatewayv1alpha1.SchemeGroupVersion.WithResource("mcproutes").GroupResource()
	backend.PrependReactor("create", "mcproutes", func(clienttesting.Action) (bool, runtime.Object, error) {
		return true, nil, apierrors.NewAlreadyExists(resource, "generated-id")
	})
	if _, err := client.CreateMCPRoute(t.Context(), request); status.Code(err) != codes.Aborted || kratoserrors.Reason(err) != "MCP_ROUTE_ALREADY_EXISTS" {
		t.Errorf("CreateMCPRoute(identity conflict) = %v, want Aborted/MCP_ROUTE_ALREADY_EXISTS", err)
	}

	backend.PrependReactor("create", "mcproutes", func(clienttesting.Action) (bool, runtime.Object, error) {
		return true, nil, apierrors.NewInvalid(schema.GroupKind{Group: gatewayv1alpha1.GroupName, Kind: "MCPRoute"}, "tools", field.ErrorList{
			field.Invalid(field.NewPath("spec", "path"), "relative", "must be absolute"),
		})
	})
	if _, err := client.CreateMCPRoute(t.Context(), request); status.Code(err) != codes.InvalidArgument || kratoserrors.Reason(err) != "MCP_ROUTE_INVALID_ARGUMENT" {
		t.Errorf("CreateMCPRoute(API validation error) = %v, want InvalidArgument/MCP_ROUTE_INVALID_ARGUMENT", err)
	}

	backend.PrependReactor("create", "mcproutes", func(clienttesting.Action) (bool, runtime.Object, error) {
		return true, nil, errors.New("private storage failure")
	})
	if _, err := client.CreateMCPRoute(t.Context(), request); status.Code(err) != codes.Internal || status.Convert(err).Message() != "服务器内部错误" {
		t.Errorf("CreateMCPRoute(storage failure) = %v, want Internal with safe public message", err)
	}
}

func TestMCPRoutePathLengthGRPC(t *testing.T) {
	for _, tt := range []struct {
		name string
		path string
		want codes.Code
	}{
		{name: "unicode at limit", path: "/" + strings.Repeat("工", 1023), want: codes.OK},
		{name: "unicode over limit", path: "/" + strings.Repeat("工", 1024), want: codes.InvalidArgument},
		{name: "ascii over limit", path: "/" + strings.Repeat("a", 1024), want: codes.InvalidArgument},
		{name: "explicit empty", want: codes.InvalidArgument},
	} {
		t.Run(tt.name, func(t *testing.T) {
			connection, backend := newTestGRPCConnection(t)
			request := &adminv1.CreateMCPRouteRequest{
				Namespace:   "team-a",
				ParentRefs:  []*adminv1.ParentReference{{Name: "edge"}},
				BackendRefs: []*adminv1.MCPBackendReference{{Name: "network", ToolPrefix: "network"}},
				Path:        ptr.To(tt.path),
			}

			_, err := adminv1.NewMCPRouteServiceClient(connection).CreateMCPRoute(t.Context(), request)
			if status.Code(err) != tt.want {
				t.Errorf("CreateMCPRoute(path length) error = %v, want %v", err, tt.want)
			}

			if tt.want != codes.OK && len(backend.Actions()) != 0 {
				t.Errorf("CreateMCPRoute(invalid path) API actions = %v, want none", backend.Actions())
			}
		})
	}
}
