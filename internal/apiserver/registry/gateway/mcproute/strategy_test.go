package mcproute

import (
	"testing"

	"github.com/google/go-cmp/cmp"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/util/validation/field"
	"sigs.k8s.io/structured-merge-diff/v6/fieldpath"

	gatewayapi "github.com/lgc202/ingate/pkg/apis/gateway"
	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
)

func TestStrategyProtectsStatusAndGeneration(t *testing.T) {
	strategy := NewStrategy(runtime.NewScheme())
	ctx := t.Context()
	if !strategy.NamespaceScoped() {
		t.Error("NamespaceScoped() = false, want true")
	}

	if strategy.AllowCreateOnUpdate(ctx) || strategy.AllowUnconditionalUpdate(ctx) {
		t.Error("MCPRoute strategy permits create-on-update or unconditional update, want both false")
	}

	route := testMCPRoute()
	route.Generation = 9
	route.Status.Parents = []gatewayapi.RouteParentStatus{{ControllerName: "gateway.ingate.io/test"}}
	strategy.PrepareForCreate(ctx, route)
	if route.Generation != 1 || len(route.Status.Parents) != 0 {
		t.Errorf("PrepareForCreate(MCPRoute) = generation %d, status %#v; want 1 and empty status", route.Generation, route.Status)
	}

	if errs := strategy.Validate(ctx, route); len(errs) != 0 {
		t.Errorf("Validate(valid MCPRoute) = %v, want no errors", errs)
	}

	route.Spec.BackendRefs = nil
	if errs := strategy.Validate(ctx, route); len(errs) == 0 {
		t.Error("Validate(no Backend) = no errors, want validation error")
	}

	route.Spec.BackendRefs = []gatewayapi.MCPBackendReference{{Name: "tool-service"}}

	missingPrefix := strategy.Validate(ctx, route)
	if len(missingPrefix) != 1 || missingPrefix[0].Field != "spec.backendRefs[0].toolPrefix" || missingPrefix[0].Type != field.ErrorTypeRequired {
		t.Errorf("Validate(single backend without prefix) = %v, want Required at spec.backendRefs[0].toolPrefix", missingPrefix)
	}

	previous := testMCPRoute()
	previous.ResourceVersion = "1"
	previous.Generation = 3
	previous.Status.Parents = []gatewayapi.RouteParentStatus{{ControllerName: "gateway.ingate.io/test"}}
	metadataOnly := previous.DeepCopy()
	metadataOnly.Labels = map[string]string{"environment": "test"}
	metadataOnly.Status = gatewayapi.MCPRouteStatus{}
	strategy.PrepareForUpdate(ctx, metadataOnly, previous)
	if metadataOnly.Generation != previous.Generation {
		t.Errorf("PrepareForUpdate(metadata only).Generation = %d, want %d", metadataOnly.Generation, previous.Generation)
	}

	if diff := cmp.Diff(previous.Status, metadataOnly.Status); diff != "" {
		t.Errorf("PrepareForUpdate(metadata only).Status mismatch (-want +got):\n%s", diff)
	}

	next := previous.DeepCopy()
	next.Spec.BackendRefs[0].Tools[0] = "list"
	next.Status = gatewayapi.MCPRouteStatus{}

	strategy.PrepareForUpdate(ctx, next, previous)
	if next.Generation != previous.Generation+1 {
		t.Errorf("PrepareForUpdate(changed tools).Generation = %d, want %d", next.Generation, previous.Generation+1)
	}

	if diff := cmp.Diff(previous.Status, next.Status); diff != "" {
		t.Errorf("PrepareForUpdate(changed tools).Status mismatch (-want +got):\n%s", diff)
	}

	if errs := strategy.ValidateUpdate(ctx, next, previous); len(errs) != 0 {
		t.Errorf("ValidateUpdate(valid MCPRoute) = %v, want no errors", errs)
	}

	next.Spec.BackendRefs[1].ToolPrefix = next.Spec.BackendRefs[0].ToolPrefix

	errs := strategy.ValidateUpdate(ctx, next, previous)
	if len(errs) != 1 || errs[0].Field != "spec.backendRefs[1].toolPrefix" || errs[0].Type != field.ErrorTypeDuplicate {
		t.Errorf("ValidateUpdate(duplicate prefix) = %v, want one Duplicate error at spec.backendRefs[1].toolPrefix", errs)
	}
}

func TestStatusStrategyProtectsSpecAndMetadata(t *testing.T) {
	previous := testMCPRoute()
	previous.Generation = 3
	previous.Labels = map[string]string{"environment": "production"}
	previous.Finalizers = []string{"gateway.ingate.io/cleanup"}
	next := previous.DeepCopy()
	next.Generation = 99
	next.Labels["environment"] = "test"
	next.Finalizers = nil
	next.Spec.BackendRefs[0].Name = "other-service"
	next.Status.Parents = []gatewayapi.RouteParentStatus{{ControllerName: "gateway.ingate.io/test"}}
	wantStatus := *next.Status.DeepCopy()

	NewStatusStrategy(runtime.NewScheme()).PrepareForUpdate(t.Context(), next, previous)
	if diff := cmp.Diff(previous.Spec, next.Spec); diff != "" {
		t.Errorf("StatusStrategy.PrepareForUpdate().Spec mismatch (-want +got):\n%s", diff)
	}

	if diff := cmp.Diff(wantStatus, next.Status); diff != "" {
		t.Errorf("StatusStrategy.PrepareForUpdate().Status mismatch (-want +got):\n%s", diff)
	}

	if diff := cmp.Diff(previous.ObjectMeta, next.ObjectMeta); diff != "" {
		t.Errorf("StatusStrategy.PrepareForUpdate().ObjectMeta mismatch (-want +got):\n%s", diff)
	}
}

func TestResetFields(t *testing.T) {
	version := fieldpath.APIVersion(gatewayv1alpha1.SchemeGroupVersion.String())
	for _, tt := range []struct {
		name string
		got  map[fieldpath.APIVersion]*fieldpath.Set
		want fieldpath.Path
	}{
		{
			name: "main resource",
			got:  NewStrategy(runtime.NewScheme()).GetResetFields(),
			want: fieldpath.MakePathOrDie("status"),
		},
		{
			name: "status",
			got:  NewStatusStrategy(runtime.NewScheme()).GetResetFields(),
			want: fieldpath.MakePathOrDie("spec"),
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if len(tt.got) != 1 || tt.got[version] == nil || tt.got[version].Size() != 1 || !tt.got[version].Has(tt.want) {
				t.Errorf("GetResetFields(%s) = %v, want only %q for %q", tt.name, tt.got, tt.want, version)
			}
		})
	}
}

func testMCPRoute() *gatewayapi.MCPRoute {
	return &gatewayapi.MCPRoute{
		ObjectMeta: metav1.ObjectMeta{Namespace: "team-a", Name: "tools"},
		Spec: gatewayapi.MCPRouteSpec{
			ParentRefs: []gatewayapi.ParentReference{{Name: "edge"}},
			BackendRefs: []gatewayapi.MCPBackendReference{
				{Name: "tool-service", ToolPrefix: "tools", Tools: []string{"search"}},
				{Name: "docs-service", ToolPrefix: "docs"},
			},
		},
	}
}
