package repository

import (
	"errors"
	"testing"

	"github.com/google/go-cmp/cmp"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	clienttesting "k8s.io/client-go/testing"

	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
	clientfake "github.com/lgc202/ingate/pkg/generated/clientset/versioned/fake"
)

func TestHTTPRouteTranslatesAPIValidationError(t *testing.T) {
	client := clientfake.NewSimpleClientset()
	want := apierrors.NewBadRequest("invalid route")
	client.PrependReactor("create", "httproutes", func(clienttesting.Action) (bool, runtime.Object, error) {
		return true, nil, want
	})
	_, err := NewHTTPRoute(client.GatewayV1alpha1(), nil).Create(t.Context(), "team-a", "invalid", gatewayv1alpha1.HTTPRouteSpec{})
	if !errors.Is(err, ErrInvalid) || !errors.Is(err, want) {
		t.Errorf("Create() error = %v, want ErrInvalid wrapping %v", err, want)
	}
}

func TestHTTPRouteDefaultingCopiesInputAndPreservesRuleOrder(t *testing.T) {
	input := gatewayv1alpha1.HTTPRoute{
		ObjectMeta: metav1.ObjectMeta{Namespace: "team-a", Name: "public"},
		Spec: gatewayv1alpha1.HTTPRouteSpec{
			ParentRefs: []gatewayv1alpha1.ParentReference{
				{Name: "edge", SectionName: "http"},
				{Name: "edge", SectionName: "admin"},
			},
			Rules: []gatewayv1alpha1.HTTPRouteRule{
				{Name: "z-first", BackendRefs: []gatewayv1alpha1.BackendReference{{Name: "first"}}},
				{
					Name: "a-second",
					Matches: []gatewayv1alpha1.HTTPRouteMatch{
						{Path: &gatewayv1alpha1.PathMatch{Type: gatewayv1alpha1.PathMatchExact, Value: "/api/"}},
						{},
					},
					BackendRefs: []gatewayv1alpha1.BackendReference{{Name: "second"}},
				},
			},
		},
	}
	before := input.DeepCopy()
	want := input.DeepCopy()
	gatewayv1alpha1.SetDefaultsHTTPRoute(want)
	client := clientfake.NewSimpleClientset()
	client.PrependReactor("create", "httproutes", func(action clienttesting.Action) (bool, runtime.Object, error) {
		route := action.(clienttesting.CreateAction).GetObject().(*gatewayv1alpha1.HTTPRoute)
		if diff := cmp.Diff(before.Spec, route.Spec); diff != "" {
			t.Errorf("Create changed spec before API server defaulting (-want +got):\n%s", diff)
		}

		gatewayv1alpha1.SetDefaultsHTTPRoute(route)

		return false, nil, nil
	})

	created, err := NewHTTPRoute(client.GatewayV1alpha1(), nil).Create(t.Context(), input.Namespace, input.Name, input.Spec)
	if err != nil {
		t.Fatal(err)
	}

	if len(created.Spec.Rules) != 2 || len(created.Spec.ParentRefs) != 2 {
		t.Fatalf("lost route children: %+v", created)
	}

	if created.Spec.Rules[0].Name != "z-first" || created.Spec.Rules[1].Name != "a-second" {
		t.Errorf("rule order = %+v", created.Spec.Rules)
	}

	if got := created.Spec.Rules[0].Matches[0].Path; got == nil || got.Type != "PathPrefix" || got.Value != "/" {
		t.Errorf("default path = %+v", got)
	}

	stored, err := client.GatewayV1alpha1().HTTPRoutes("team-a").Get(t.Context(), input.Name, metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}

	if diff := cmp.Diff(want.Spec, stored.Spec); diff != "" {
		t.Errorf("saved spec (-want +got):\n%s", diff)
	}

	created.Spec.Rules[1].Matches[0].Path.Value = "/changed"
	if diff := cmp.Diff(before, &input); diff != "" {
		t.Errorf("conversion mutated caller input (-want +got):\n%s", diff)
	}
}
