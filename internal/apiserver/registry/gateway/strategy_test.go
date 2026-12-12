package gateway

import (
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/fields"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	genericregistry "k8s.io/apiserver/pkg/registry/generic/registry"
	"k8s.io/apiserver/pkg/registry/rest"
	"k8s.io/apiserver/pkg/storage"
	"sigs.k8s.io/structured-merge-diff/v6/fieldpath"

	gatewayapi "github.com/lgc202/ingate/pkg/apis/gateway"
	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
)

func TestResourceStrategyBehavior(t *testing.T) {
	stores := openTestStores(t)
	gwStore := stores["gateways"].(*genericregistry.Store)
	ctx := t.Context()

	if !gwStore.CreateStrategy.NamespaceScoped() {
		t.Error("NamespaceScoped() = false, want true")
	}

	if gwStore.UpdateStrategy.AllowCreateOnUpdate(ctx) {
		t.Error("AllowCreateOnUpdate() = true, want false")
	}

	if gwStore.UpdateStrategy.AllowUnconditionalUpdate(ctx) {
		t.Error("AllowUnconditionalUpdate() = true, want false")
	}

	created := testGateway()
	created.Generation = 9
	created.Status.Conditions = []metav1.Condition{{Type: "Accepted"}}
	gwStore.CreateStrategy.PrepareForCreate(ctx, created)
	if created.Generation != 1 || len(created.Status.Conditions) != 0 {
		t.Errorf("PrepareForCreate() = (gen %d, conds %v), want (1, empty)", created.Generation, created.Status.Conditions)
	}

	for _, tt := range []struct {
		name           string
		changeSpec     bool
		wantGeneration int64
	}{
		{name: "metadata only", wantGeneration: 3},
		{name: "spec changed", changeSpec: true, wantGeneration: 4},
	} {
		t.Run(tt.name, func(t *testing.T) {
			previous := testGateway()
			previous.Generation = 3
			previous.Status.Conditions = []metav1.Condition{{Type: "Accepted"}}

			next := previous.DeepCopy()
			next.Generation = 99
			next.Status = gatewayapi.GatewayStatus{}
			if tt.changeSpec {
				next.Spec.Listeners[0].Port = 8080
			}

			gwStore.UpdateStrategy.PrepareForUpdate(ctx, next, previous)
			if next.Generation != tt.wantGeneration {
				t.Errorf("PrepareForUpdate() generation = %d, want %d", next.Generation, tt.wantGeneration)
			}

			if diff := cmp.Diff(previous.Status, next.Status); diff != "" {
				t.Errorf("PrepareForUpdate() status mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

func TestStatusStrategyAndResetFields(t *testing.T) {
	stores := openTestStores(t)
	gwStore := stores["gateways"].(*genericregistry.Store)
	statusStorage := stores["gateways/status"].(*statusREST)
	ctx := t.Context()

	previous := testGateway()
	previous.Generation = 3
	previous.ResourceVersion = "1"
	previous.Labels = map[string]string{"environment": "production"}
	previous.Annotations = map[string]string{"owner": "platform"}
	previous.Finalizers = []string{"gateway.ingate.io/cleanup"}

	next := previous.DeepCopy()
	next.ResourceVersion = "2"
	next.Generation = 99
	next.Labels["environment"] = "test"
	next.Annotations["owner"] = "other"
	next.Finalizers = nil
	next.Spec.Listeners[0].Port = 8080
	next.Status.Conditions = []metav1.Condition{{
		Type:               "Accepted",
		Status:             metav1.ConditionTrue,
		ObservedGeneration: 3,
		LastTransitionTime: metav1.NewTime(time.Unix(1, 0)),
		Reason:             "Accepted",
	}}
	wantStatus := *next.Status.DeepCopy()

	statusStorage.store.UpdateStrategy.PrepareForUpdate(ctx, next, previous)
	if diff := cmp.Diff(previous.Spec, next.Spec); diff != "" {
		t.Errorf("status PrepareForUpdate() spec mismatch (-want +got):\n%s", diff)
	}

	if diff := cmp.Diff(wantStatus, next.Status); diff != "" {
		t.Errorf("status PrepareForUpdate() status mismatch (-want +got):\n%s", diff)
	}

	if next.Generation != previous.Generation ||
		cmp.Diff(previous.Labels, next.Labels) != "" ||
		cmp.Diff(previous.Annotations, next.Annotations) != "" ||
		cmp.Diff(previous.Finalizers, next.Finalizers) != "" {
		t.Error("status PrepareForUpdate() did not preserve non-status metadata")
	}

	if errs := statusStorage.store.UpdateStrategy.ValidateUpdate(ctx, next, previous); len(errs) != 0 {
		t.Errorf("status ValidateUpdate() errors = %v, want none", errs)
	}

	next.Status.Conditions[0].ObservedGeneration = 4
	if errs := statusStorage.store.UpdateStrategy.ValidateUpdate(ctx, next, previous); len(errs) != 1 ||
		errs[0].Field != "status.conditions[0].observedGeneration" {
		t.Errorf("status ValidateUpdate(observedGeneration=4) = %v, want observedGeneration error", errs)
	}

	version := fieldpath.APIVersion(gatewayv1alpha1.SchemeGroupVersion.String())
	for _, tt := range []struct {
		name string
		got  map[fieldpath.APIVersion]*fieldpath.Set
		want fieldpath.Path
	}{
		{name: "main resource", got: gwStore.ResetFieldsStrategy.GetResetFields(), want: fieldpath.MakePathOrDie("status")},
		{name: "status subresource", got: statusStorage.GetResetFields(), want: fieldpath.MakePathOrDie("spec")},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if len(tt.got) != 1 || tt.got[version] == nil || tt.got[version].Size() != 1 || !tt.got[version].Has(tt.want) {
				t.Errorf("GetResetFields() = %v, want only %q for %q", tt.got, tt.want, version)
			}
		})
	}

	for _, name := range []string{"consumers", "consumerkeys"} {
		store := stores[name].(*genericregistry.Store)
		if store.ResetFieldsStrategy != nil {
			t.Errorf("%s unexpectedly sets ResetFieldsStrategy", name)
		}
	}
}

func TestBackendSortsEndpointsOnCreateAndUpdate(t *testing.T) {
	stores := openTestStores(t)
	store := stores["backends"].(*genericregistry.Store)
	ctx := t.Context()

	backend := &gatewayapi.Backend{
		ObjectMeta: metav1.ObjectMeta{Namespace: "team-a", Name: "upstream"},
		Spec: gatewayapi.BackendSpec{
			Endpoints: []gatewayapi.Endpoint{
				{Address: "10.0.0.2", Port: 8080, Weight: 1},
				{Address: "10.0.0.1", Port: 9090, Weight: 1},
				{Address: "10.0.0.1", Port: 8080, Weight: 1},
			},
		},
	}
	want := []gatewayapi.Endpoint{
		{Address: "10.0.0.1", Port: 8080, Weight: 1},
		{Address: "10.0.0.1", Port: 9090, Weight: 1},
		{Address: "10.0.0.2", Port: 8080, Weight: 1},
	}

	store.CreateStrategy.PrepareForCreate(ctx, backend)
	if diff := cmp.Diff(want, backend.Spec.Endpoints); diff != "" {
		t.Errorf("PrepareForCreate() endpoints mismatch (-want +got):\n%s", diff)
	}

	next := backend.DeepCopy()
	next.Spec.Endpoints = []gatewayapi.Endpoint{want[2], want[0], want[1]}
	store.UpdateStrategy.PrepareForUpdate(ctx, next, backend)
	if diff := cmp.Diff(want, next.Spec.Endpoints); diff != "" {
		t.Errorf("PrepareForUpdate() endpoints mismatch (-want +got):\n%s", diff)
	}

	if next.Generation != backend.Generation {
		t.Errorf("PrepareForUpdate(reordered identical endpoints) generation = %d, want %d", next.Generation, backend.Generation)
	}
}

func TestConsumerKeyFieldSelectors(t *testing.T) {
	stores := openTestStores(t)
	store := stores["consumerkeys"].(*genericregistry.Store)
	key := &gatewayapi.ConsumerKey{
		ObjectMeta: metav1.ObjectMeta{
			Namespace:       "team-a",
			Name:            "key-1",
			Labels:          map[string]string{"tier": "prod"},
			OwnerReferences: []metav1.OwnerReference{{UID: types.UID("owner-uid-1")}},
		},
		Spec: gatewayapi.ConsumerKeySpec{ConsumerName: "alice"},
	}

	for _, tt := range []struct {
		name     string
		selector fields.Selector
		want     bool
	}{
		{name: "matching consumerName", selector: fields.OneTermEqualSelector("spec.consumerName", "alice"), want: true},
		{name: "other consumerName", selector: fields.OneTermEqualSelector("spec.consumerName", "bob"), want: false},
		{name: "matching owner UID", selector: fields.OneTermEqualSelector("metadata.ownerReferences.uid", "owner-uid-1"), want: true},
		{name: "other owner UID", selector: fields.OneTermEqualSelector("metadata.ownerReferences.uid", "owner-uid-2"), want: false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			predicate := store.PredicateFunc(labels.Everything(), tt.selector)
			got, err := predicate.Matches(key)
			if err != nil || got != tt.want {
				t.Errorf("Matches(%q) = (%t, %v), want (%t, nil)", tt.selector, got, err, tt.want)
			}
		})
	}
}

func openTestStores(t *testing.T) map[string]rest.Storage {
	t.Helper()
	options := &registryOptions{attrs: make(map[string]storage.AttrFunc)}
	stores, err := NewStorage(runtime.NewScheme(), options)
	if err != nil {
		t.Fatalf("NewStorage() error = %v", err)
	}

	t.Cleanup(func() {
		for _, store := range stores {
			store.Destroy()
		}
	})

	return stores
}

func testGateway() *gatewayapi.Gateway {
	return &gatewayapi.Gateway{
		ObjectMeta: metav1.ObjectMeta{Namespace: "team-a", Name: "edge"},
		Spec: gatewayapi.GatewaySpec{
			Listeners: []gatewayapi.Listener{{Name: "http", Protocol: gatewayapi.ProtocolHTTP, Port: 80}},
		},
	}
}
