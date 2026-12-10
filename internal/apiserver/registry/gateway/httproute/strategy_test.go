package httproute

import (
	"context"
	"testing"

	"github.com/google/go-cmp/cmp"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/util/validation/field"
	"sigs.k8s.io/structured-merge-diff/v6/fieldpath"

	gatewayapi "github.com/lgc202/ingate/pkg/apis/gateway"
	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
)

func TestStrategy(t *testing.T) {
	strategy := NewStrategy(runtime.NewScheme())
	ctx := context.Background()

	if !strategy.NamespaceScoped() {
		t.Error("NamespaceScoped() = false, want true")
	}

	if strategy.AllowCreateOnUpdate(ctx) {
		t.Error("AllowCreateOnUpdate() = true, want false")
	}

	if strategy.AllowUnconditionalUpdate(ctx) {
		t.Error("AllowUnconditionalUpdate() = true, want false")
	}

	route := testHTTPRoute()
	route.Generation = 9
	route.Status.Parents = []gatewayapi.RouteParentStatus{{
		ParentRef:      gatewayapi.ParentReference{Name: "edge"},
		ControllerName: "gateway.ingate.io/test",
		Conditions:     []metav1.Condition{{Type: "Accepted"}},
	}}
	strategy.PrepareForCreate(ctx, route)
	if route.Generation != 1 || len(route.Status.Parents) != 0 {
		t.Errorf("PrepareForCreate(HTTPRoute) = generation %d, status %#v; want 1 and empty status",
			route.Generation, route.Status)
	}

	previous := testHTTPRoute()
	previous.Generation = 3
	previous.Status.Parents = []gatewayapi.RouteParentStatus{{
		ParentRef:      gatewayapi.ParentReference{Name: "edge"},
		ControllerName: "gateway.ingate.io/test",
		Conditions:     []metav1.Condition{{Type: "Accepted"}},
	}}

	metadataOnly := previous.DeepCopy()
	metadataOnly.Status = gatewayapi.HTTPRouteStatus{}
	strategy.PrepareForUpdate(ctx, metadataOnly, previous)
	if metadataOnly.Generation != 3 {
		t.Errorf("PrepareForUpdate(metadata only) generation = %d, want 3", metadataOnly.Generation)
	}

	next := previous.DeepCopy()
	next.Spec.Rules[0].Matches[0].Path.Value = "/v1"
	next.Status = gatewayapi.HTTPRouteStatus{}
	strategy.PrepareForUpdate(ctx, next, previous)
	if next.Generation != 4 {
		t.Errorf("PrepareForUpdate(spec changed) generation = %d, want 4", next.Generation)
	}

	if diff := cmp.Diff(previous.Status, next.Status); diff != "" {
		t.Errorf("PrepareForUpdate(spec changed) status mismatch (-want +got):\n%s", diff)
	}
}

func TestRateLimitStrategy(t *testing.T) {
	strategy := NewStrategy(runtime.NewScheme())
	ctx := t.Context()
	route := testHTTPRoute()
	route.Spec.RateLimit = &gatewayapi.RouteRateLimitConfig{
		FailureMode: gatewayapi.RateLimitFailureModeFailOpen,
		Rules: []gatewayapi.RateLimitRule{
			{Name: "rps", Metric: gatewayapi.RateLimitMetricRequests, Window: gatewayapi.RateLimitWindowSecond, Limit: 10},
		},
	}

	strategy.PrepareForCreate(ctx, route)
	if errs := strategy.Validate(ctx, route); len(errs) != 0 {
		t.Fatalf("Validate(HTTPRoute with rate limit) errors = %v, want none", errs)
	}

	route.ResourceVersion = "1"
	invalid := route.DeepCopy()
	invalid.Spec.RateLimit.Rules[0].Metric = gatewayapi.RateLimitMetricTokens

	strategy.PrepareForUpdate(ctx, invalid, route)
	if errs := strategy.ValidateUpdate(ctx, invalid, route); len(errs) != 1 ||
		errs[0].Field != "spec.rateLimit.rules[0].metric" || errs[0].Type != field.ErrorTypeNotSupported {
		t.Errorf("ValidateUpdate(Tokens) errors = %v, want NotSupported at spec.rateLimit.rules[0].metric", errs)
	}

	cleared := route.DeepCopy()
	cleared.Spec.RateLimit = nil

	strategy.PrepareForUpdate(ctx, cleared, route)
	if errs := strategy.ValidateUpdate(ctx, cleared, route); len(errs) != 0 {
		t.Errorf("ValidateUpdate(cleared rate limit) errors = %v, want none", errs)
	}

	if cleared.Spec.RateLimit != nil || cleared.Generation != route.Generation+1 {
		t.Errorf("PrepareForUpdate(cleared rate limit) = %+v, generation %d, want nil and %d",
			cleared.Spec.RateLimit, cleared.Generation, route.Generation+1)
	}
}

func TestStatusStrategy(t *testing.T) {
	previous := testHTTPRoute()
	previous.Generation = 3
	previous.Labels = map[string]string{"environment": "production"}
	previous.Finalizers = []string{"gateway.ingate.io/cleanup"}

	next := previous.DeepCopy()
	next.Generation = 99
	next.Labels["environment"] = "test"
	next.Finalizers = nil
	next.Spec.Rules[0].Matches[0].Path.Value = "/v1"
	next.Status.Parents = []gatewayapi.RouteParentStatus{{
		ParentRef:      gatewayapi.ParentReference{Name: "edge"},
		ControllerName: "gateway.ingate.io/test",
		Conditions:     []metav1.Condition{{Type: "Accepted"}},
	}}
	wantStatus := *next.Status.DeepCopy()

	NewStatusStrategy(runtime.NewScheme()).PrepareForUpdate(context.Background(), next, previous)
	if diff := cmp.Diff(previous.Spec, next.Spec); diff != "" {
		t.Errorf("StatusStrategy.PrepareForUpdate() spec mismatch (-want +got):\n%s", diff)
	}

	if diff := cmp.Diff(wantStatus, next.Status); diff != "" {
		t.Errorf("StatusStrategy.PrepareForUpdate() status mismatch (-want +got):\n%s", diff)
	}

	if next.Generation != previous.Generation {
		t.Errorf("StatusStrategy.PrepareForUpdate() generation = %d, want %d",
			next.Generation, previous.Generation)
	}

	if diff := cmp.Diff(previous.Labels, next.Labels); diff != "" {
		t.Errorf("StatusStrategy.PrepareForUpdate() labels mismatch (-want +got):\n%s", diff)
	}

	if diff := cmp.Diff(previous.Finalizers, next.Finalizers); diff != "" {
		t.Errorf("StatusStrategy.PrepareForUpdate() finalizers mismatch (-want +got):\n%s", diff)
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
				t.Errorf("GetResetFields() = %v, want only %q for %q", tt.got, tt.want, version)
			}
		})
	}
}

func testHTTPRoute() *gatewayapi.HTTPRoute {
	return &gatewayapi.HTTPRoute{
		ObjectMeta: metav1.ObjectMeta{Namespace: "team-a", Name: "api"},
		Spec: gatewayapi.HTTPRouteSpec{
			ParentRefs: []gatewayapi.ParentReference{{Name: "edge", SectionName: "http"}},
			Rules: []gatewayapi.HTTPRouteRule{{
				Matches: []gatewayapi.HTTPRouteMatch{{
					Path: &gatewayapi.PathMatch{Type: gatewayapi.PathMatchPrefix, Value: "/api"},
				}},
				BackendRefs: []gatewayapi.BackendReference{{Name: "backend"}},
			}},
		},
	}
}
