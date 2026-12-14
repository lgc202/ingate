package store

import (
	"errors"
	"testing"

	"github.com/google/go-cmp/cmp"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	clienttesting "k8s.io/client-go/testing"
	"k8s.io/utils/ptr"

	"github.com/lgc202/ingate/internal/adminapi/errno"
	"github.com/lgc202/ingate/internal/adminapi/types"
	dbgen "github.com/lgc202/ingate/internal/pkg/db/postgres/gen"
	"github.com/lgc202/ingate/internal/pkg/db/postgres/jsonb"
	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
	clientfake "github.com/lgc202/ingate/pkg/generated/clientset/versioned/fake"
)

func TestModelRouteUpdatePreservesAPIConflictCause(t *testing.T) {
	seed := &gatewayv1alpha1.ModelRoute{
		ObjectMeta: metav1.ObjectMeta{Namespace: "team-a", Name: "models", ResourceVersion: "7"},
		Spec: gatewayv1alpha1.ModelRouteSpec{
			ParentRefs: []gatewayv1alpha1.ParentReference{{Name: "edge"}},
			Rules: []gatewayv1alpha1.ModelRouteRule{{
				BackendRefs: []gatewayv1alpha1.AIBackendReference{{Name: "backend"}},
			}},
		},
	}
	client := clientfake.NewSimpleClientset(seed)
	resource := gatewayv1alpha1.SchemeGroupVersion.WithResource("modelroutes").GroupResource()
	storageErr := apierrors.NewConflict(resource, "models", errors.New("concurrent update"))
	client.PrependReactor("update", "modelroutes", func(clienttesting.Action) (bool, runtime.Object, error) {
		return true, nil, storageErr
	})

	routes := NewModelRoutes(client.GatewayV1alpha1(), nil)
	next := seed.DeepCopy()
	next.Spec.DisplayName = "新名称"

	got, err := routes.Update(t.Context(), next.Namespace, next.Name, next.ResourceVersion, next.Spec)
	if !errors.Is(err, errno.ErrConflict) || !errors.Is(err, storageErr) {
		t.Errorf("ModelRoute.Update(API race) error = %v, want errno.ErrConflict and API cause", err)
	}

	if diff := cmp.Diff(types.Resource[gatewayv1alpha1.ModelRouteSpec]{}, got); diff != "" {
		t.Errorf("ModelRoute.Update(API race) returned partial result (-want +got):\n%s", diff)
	}

	stored, err := client.GatewayV1alpha1().ModelRoutes("team-a").Get(t.Context(), "models", metav1.GetOptions{})
	if err != nil {
		t.Fatalf("Get(ModelRoute after API race) error = %v, want nil", err)
	}

	if diff := cmp.Diff(seed, stored); diff != "" {
		t.Errorf("ModelRoute.Update(API race) changed state (-want +got):\n%s", diff)
	}
}

func TestMCPRouteUpdatePreservesAPIConflictAndDoesNotAliasProjectionTools(t *testing.T) {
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

	routes := NewMCPRoutes(client.GatewayV1alpha1(), nil)
	next := seed.DeepCopy()
	next.Spec.DisplayName = "新名称"

	got, err := routes.Update(t.Context(), next.Namespace, next.Name, next.ResourceVersion, next.Spec)
	if !errors.Is(err, errno.ErrConflict) || !errors.Is(err, storageErr) {
		t.Errorf("MCPRoute.Update(API race) error = %v, want errno.ErrConflict and API cause", err)
	}

	if diff := cmp.Diff(types.Resource[gatewayv1alpha1.MCPRouteSpec]{}, got); diff != "" {
		t.Errorf("MCPRoute.Update(API race) returned partial result (-want +got):\n%s", diff)
	}

	projected := dbgen.MCPRoute{BackendRefs: []jsonb.MCPRouteBackendRef{
		{Name: "mcp-docs", ToolPrefix: "docs", Tools: []string{"get"}},
		{Name: "mcp-search", ToolPrefix: "search", Tools: []string{"find"}},
	}}
	info := mcpRouteFromDB(projected)
	info.Spec.BackendRefs[1].Tools[0] = "other-tool"
	if got := projected.BackendRefs[1].Tools[0]; got != "find" {
		t.Errorf("PostgreSQL projection tool after mutating MCPRoute = %q, want find", got)
	}
}
