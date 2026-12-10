package gateway

import (
	"testing"

	"github.com/google/go-cmp/cmp"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/lgc202/ingate/internal/controllermanager/dataplane"
	"github.com/lgc202/ingate/internal/pkg/aidataplane"
	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
)

func TestCompileNetworkBackend(t *testing.T) {
	backend := &gatewayv1alpha1.Backend{
		ObjectMeta: metav1.ObjectMeta{Namespace: "team-a", Name: "orders", Generation: 3, DeletionTimestamp: new(metav1.Unix(2, 0))},
		Spec: gatewayv1alpha1.BackendSpec{
			DisplayName: "订单后端",
			Endpoints: []gatewayv1alpha1.Endpoint{
				{Address: "z.example.com", Port: 443, Weight: 2},
				{Address: "a.example.com", Port: 8443, Weight: 1},
			},
			TLS: &gatewayv1alpha1.BackendTLSSettings{SNI: "orders.example.com", WellKnownCACertificates: "System"},
		},
		Status: gatewayv1alpha1.BackendStatus{Conditions: []metav1.Condition{{Type: "Accepted"}}},
	}
	before := backend.DeepCopy()
	want := &networkBackend{
		key: client.ObjectKey{Namespace: "team-a", Name: "orders"},
		endpoints: []dataplane.Endpoint{
			{Address: "a.example.com", Port: 8443, Weight: 1},
			{Address: "z.example.com", Port: 443, Weight: 2},
		},
		tls:      &gatewayv1alpha1.BackendTLSSettings{SNI: "orders.example.com", WellKnownCACertificates: "System"},
		deleting: true,
	}

	got := compileNetworkBackend(backend)

	if diff := cmp.Diff(want, got, cmp.AllowUnexported(networkBackend{})); diff != "" {
		t.Errorf("compileNetworkBackend() mismatch (-want +got):\n%s", diff)
	}

	wantHTTP := dataplane.Backend{
		Name: "team-a/orders", Endpoints: want.endpoints,
		TLS: &dataplane.BackendTLSSettings{SNI: "orders.example.com"},
	}
	if diff := cmp.Diff(wantHTTP, got.httpBackend()); diff != "" {
		t.Errorf("httpBackend() mismatch (-want +got):\n%s", diff)
	}

	wantAI := aidataplane.NetworkBackend{
		Name: "team-a/orders",
		Endpoints: []aidataplane.Endpoint{
			{Address: "a.example.com", Port: 8443, Weight: 1},
			{Address: "z.example.com", Port: 443, Weight: 2},
		},
		TLS: &aidataplane.BackendTLSSettings{SNI: "orders.example.com", WellKnownCACertificates: "System"},
	}
	if diff := cmp.Diff(wantAI, got.aiBackend()); diff != "" {
		t.Errorf("aiBackend() mismatch (-want +got):\n%s", diff)
	}

	got.endpoints[0].Address = "changed.example.com"
	got.tls.SNI = "changed.example.com"
	if diff := cmp.Diff(before, backend); diff != "" {
		t.Errorf("network result shares source fields (-want +got):\n%s", diff)
	}
}

func TestNetworkBackendIdentityIncludesNamespace(t *testing.T) {
	var backends []*networkBackend
	for _, namespace := range []string{"team-a", "team-b"} {
		backend := backendResource("orders")
		backend.Namespace = namespace
		backends = append(backends, compileNetworkBackend(&backend))
	}

	source := newCompilationSource(nil)
	for _, backend := range backends {
		source.backends[backend.ResourceName()] = backend
	}

	if got := len(source.snapshot().backends); got != 2 {
		t.Fatalf("network collection size = %d, want 2 namespaced Backends", got)
	}

	for _, backend := range backends {
		if got := source.backend(backend.key); got != backend {
			t.Errorf("GetKey(%s/orders) = %v, want matching Backend", backend.key.Namespace, got)
		}
	}

	if got := source.backend(client.ObjectKey{Name: "orders"}); got != nil {
		t.Errorf("GetKey(orders) = %v, want no unscoped Backend", got)
	}
}

func TestNetworkBackendPublicationOwnsTLSAndAIDerivations(t *testing.T) {
	backend := backendResource("orders")
	backend.Spec.TLS = &gatewayv1alpha1.BackendTLSSettings{SNI: "orders.example.com", WellKnownCACertificates: "System"}
	compiled := compileNetworkBackend(&backend)
	want := compileNetworkBackend(&backend)

	http := compiled.httpBackend()
	ai := compiled.aiBackend()
	http.TLS.SNI = "http.example.com"
	ai.Endpoints[0].Address = "ai.example.com"
	ai.TLS.SNI = "ai.example.com"
	ai.TLS.WellKnownCACertificates = "changed"

	if diff := cmp.Diff(want, compiled, cmp.AllowUnexported(networkBackend{})); diff != "" {
		t.Errorf("publication modified cached network result (-want +got):\n%s", diff)
	}
}
