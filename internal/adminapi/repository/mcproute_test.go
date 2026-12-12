package repository

import (
	"errors"
	"testing"

	"github.com/google/go-cmp/cmp"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	clienttesting "k8s.io/client-go/testing"
	"k8s.io/utils/ptr"

	"github.com/lgc202/ingate/internal/pkg/projection/mysql"
	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
	clientfake "github.com/lgc202/ingate/pkg/generated/clientset/versioned/fake"
)

func TestMCPRouteUpdatePreservesAPIConflictCause(t *testing.T) {
	seed := &gatewayv1alpha1.MCPRoute{
		ObjectMeta: metav1.ObjectMeta{Namespace: "team-a", Name: "tools", ResourceVersion: "7"},
		Spec: gatewayv1alpha1.MCPRouteSpec{
			ParentRefs:  []gatewayv1alpha1.ParentReference{{Name: "edge"}},
			Path:        ptr.To("/tools/mcp"),
			BackendRefs: []gatewayv1alpha1.MCPBackendReference{{Name: "backend", ToolPrefix: "backend"}},
		},
	}
	client := clientfake.NewSimpleClientset(seed)
	resource := gatewayv1alpha1.SchemeGroupVersion.WithResource("mcproutes").GroupResource()
	storageErr := apierrors.NewConflict(resource, "tools", errors.New("concurrent update"))
	client.PrependReactor("update", "mcproutes", func(clienttesting.Action) (bool, runtime.Object, error) {
		return true, nil, storageErr
	})
	routes := NewMCPRoute(client.GatewayV1alpha1(), nil)
	next := seed.DeepCopy()
	next.Spec.DisplayName = "新名称"
	got, err := routes.Update(t.Context(), next.Namespace, next.Name, next.ResourceVersion, next.Spec)
	if !errors.Is(err, ErrConflict) || !errors.Is(err, storageErr) {
		t.Errorf("MCPRoute.Update(API race) error = %v, want ErrConflict and API cause", err)
	}

	if diff := cmp.Diff(Resource[gatewayv1alpha1.MCPRouteSpec]{}, got); diff != "" {
		t.Errorf("MCPRoute.Update(API race) returned partial result (-want +got):\n%s", diff)
	}

	stored, err := client.GatewayV1alpha1().MCPRoutes("team-a").Get(t.Context(), "tools", metav1.GetOptions{})
	if err != nil {
		t.Fatalf("Get(MCPRoute after API race) error = %v, want nil", err)
	}

	if diff := cmp.Diff(seed, stored); diff != "" {
		t.Errorf("MCPRoute.Update(API race) changed state (-want +got):\n%s", diff)
	}
}

func TestMCPRouteInfoDoesNotAliasAPIObject(t *testing.T) {
	route := &gatewayv1alpha1.MCPRoute{
		ObjectMeta: metav1.ObjectMeta{Namespace: "team-a", Name: "tools"},
		Spec: gatewayv1alpha1.MCPRouteSpec{
			ParentRefs: []gatewayv1alpha1.ParentReference{{Name: "edge"}},
			Path:       ptr.To("/tools/mcp"),
			BackendRefs: []gatewayv1alpha1.MCPBackendReference{
				{Name: "mcp-docs", ToolPrefix: "docs", Tools: []string{"get"}},
				{Name: "mcp-search", ToolPrefix: "search", Tools: []string{"find"}},
			},
		},
	}
	want := route.DeepCopy()

	info := mcpRouteFromAPI(route)
	info.Spec.ParentRefs[0].Name = "other-edge"
	*info.Spec.Path = "/other"
	info.Spec.BackendRefs[0].Name = "other-backend"
	info.Spec.BackendRefs[1].Tools[0] = "other-tool"

	if diff := cmp.Diff(want, route); diff != "" {
		t.Errorf("mutating MCPRouteInfo changed API object (-want +got):\n%s", diff)
	}
}

func TestMCPRouteInfoDoesNotAliasMySQLBackendTools(t *testing.T) {
	route := mysql.MCPRoute{BackendRefs: []mysql.MCPRouteBackendRef{
		{Name: "mcp-docs", ToolPrefix: "docs", Tools: []string{"get"}},
		{Name: "mcp-search", ToolPrefix: "search", Tools: []string{"find"}},
	}}

	info := mcpRouteFromMySQL(route)
	want := []gatewayv1alpha1.MCPBackendReference{
		{Name: "mcp-docs", ToolPrefix: "docs", Tools: []string{"get"}},
		{Name: "mcp-search", ToolPrefix: "search", Tools: []string{"find"}},
	}
	if diff := cmp.Diff(want, info.Spec.BackendRefs); diff != "" {
		t.Fatalf("mcpRouteFromMySQL(backend refs) mismatch (-want +got):\n%s", diff)
	}

	info.Spec.BackendRefs[1].Tools[0] = "other-tool"
	if got := route.BackendRefs[1].Tools[0]; got != "find" {
		t.Errorf("MySQL projection tool after mutating MCPRouteInfo = %q, want find", got)
	}
}
