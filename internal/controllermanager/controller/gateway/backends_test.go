package gateway

import (
	"context"
	"reflect"
	"slices"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/google/go-cmp/cmp"
	"google.golang.org/protobuf/proto"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/lgc202/ingate/internal/controllermanager/dataplane"
	"github.com/lgc202/ingate/internal/pkg/aidataplane"
	aidataplanev1 "github.com/lgc202/ingate/internal/pkg/rpc/gen/aidataplane/v1"
	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
)

func TestBackendResolvedRefsFollowDependencies(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fixtures := authenticatedFixtures()
		network := fixtures.backends.Items[0].DeepCopy()
		secret := fixtures.secrets.Items[0].DeepCopy()
		fixtures.backends.Items = nil
		fixtures.secrets.Items = nil
		model := &fixtures.aiBackends.Items[0]
		mcp := &fixtures.mcpBackends.Items[0]
		mcp.Spec.BackendRef.Name = network.Name
		model.UID, model.Generation = "model", 2
		mcp.UID, mcp.Generation = "mcp", 3
		other := metav1.Condition{Type: "Other", Status: metav1.ConditionTrue, Reason: "Preserved", LastTransitionTime: metav1.Now()}
		model.Status.Conditions = []metav1.Condition{other}
		mcp.Status.Conditions = []metav1.Condition{other}

		s, producers := newCompilationTestSource(t, fixtures)
		startCompilationTestSource(t, s)
		synctest.Wait()
		apiClient := aiResourceClient(t, fixtures)
		publisher := aiPublisherStub{
			publisherFunc: func(context.Context, dataplane.Config) error { return nil },
			publishAI:     func(context.Context, aidataplane.Config) error { return nil },
		}
		reconciler := New(apiClient, publisher)
		reconciler.sources = s
		check := func(reason string, want metav1.ConditionStatus) {
			t.Helper()
			_, err := reconciler.Reconcile(t.Context(), sharedRequest())
			if err != nil {
				t.Fatalf("Reconcile(%s) error = %v, want nil", reason, err)
			}

			var storedModel gatewayv1alpha1.AIBackend
			var storedMCP gatewayv1alpha1.MCPBackend
			if err := apiClient.Get(t.Context(), client.ObjectKeyFromObject(model), &storedModel); err != nil {
				t.Fatalf("get model backend: %v", err)
			}

			if err := apiClient.Get(t.Context(), client.ObjectKeyFromObject(mcp), &storedMCP); err != nil {
				t.Fatalf("get MCP backend: %v", err)
			}

			assertBackendCondition(t, &storedModel, storedModel.Status.Conditions, reason, want)
			assertBackendCondition(t, &storedMCP, storedMCP.Status.Conditions, reason, want)
		}
		secretEvents := producers[reflect.TypeFor[*corev1.Secret]()]
		networkEvents := producers[reflect.TypeFor[*gatewayv1alpha1.Backend]()]

		check("SecretNotFound", metav1.ConditionFalse)
		invalid := secret.DeepCopy()
		invalid.Type = corev1.SecretTypeTLS
		secretEvents.Add(invalid)
		synctest.Wait()
		check("InvalidSecret", metav1.ConditionFalse)

		malformed := secret.DeepCopy()
		malformed.Data["apiKey"] = []byte("malformed\nkey")
		secretEvents.Modify(malformed)
		synctest.Wait()
		check("InvalidSecret", metav1.ConditionFalse)

		secretEvents.Modify(secret)
		synctest.Wait()
		check("BackendNotFound", metav1.ConditionFalse)

		networkEvents.Add(network)
		synctest.Wait()
		check("ResolvedRefs", metav1.ConditionTrue)

		deleting := network.DeepCopy()
		deleting.DeletionTimestamp = new(metav1.Now())
		networkEvents.Modify(deleting)
		synctest.Wait()
		check("BackendNotFound", metav1.ConditionFalse)

		networkEvents.Modify(network)
		synctest.Wait()
		check("ResolvedRefs", metav1.ConditionTrue)

		var stored gatewayv1alpha1.MCPBackend
		key := client.ObjectKeyFromObject(mcp)
		if err := apiClient.Get(t.Context(), key, &stored); err != nil {
			t.Fatalf("get MCP backend before repeat: %v", err)
		}

		version := stored.ResourceVersion
		check("ResolvedRefs", metav1.ConditionTrue)
		if err := apiClient.Get(t.Context(), key, &stored); err != nil {
			t.Fatalf("get MCP backend after repeat: %v", err)
		}

		if stored.ResourceVersion != version {
			t.Errorf("unchanged status resource version = %q, want %q", stored.ResourceVersion, version)
		}
	})
}

func TestBackendStatusRejectsStaleIdentity(t *testing.T) {
	for _, tt := range []struct {
		name       string
		uid        string
		generation int64
		deleting   bool
	}{
		{name: "different UID", uid: "old", generation: 2},
		{name: "different generation", uid: "current", generation: 1},
		{name: "deleting", uid: "current", generation: 2, deleting: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			backend := &gatewayv1alpha1.MCPBackend{ObjectMeta: metav1.ObjectMeta{
				Namespace: "team-a", Name: "service", UID: "current", Generation: 2,
			}}
			if tt.deleting {
				backend.DeletionTimestamp = new(metav1.Now())
				backend.Finalizers = []string{"test.ingate.io/hold"}
			}

			apiClient := newFakeClient(t, backend)
			reconciler := New(apiClient, aiPublisherStub{})
			status := backendStatus{
				key: client.ObjectKeyFromObject(backend),
				uid: types.UID(tt.uid),
				condition: metav1.Condition{
					Type: "ResolvedRefs", Status: metav1.ConditionTrue, ObservedGeneration: tt.generation,
					Reason: "ResolvedRefs",
				},
			}
			snapshot := publication{mcpStatuses: []backendStatus{status}}

			if err := reconciler.reconcileBackendStatuses(t.Context(), snapshot); err != nil {
				t.Fatalf("reconcileBackendStatuses(%s) error = %v, want nil", tt.name, err)
			}

			var stored gatewayv1alpha1.MCPBackend
			if err := apiClient.Get(t.Context(), status.key, &stored); err != nil {
				t.Fatalf("get MCP backend: %v", err)
			}

			if len(stored.Status.Conditions) != 0 {
				t.Errorf("stored conditions after %s = %v, want none", tt.name, stored.Status.Conditions)
			}
		})
	}
}

func assertBackendCondition(
	t *testing.T,
	backend client.Object,
	conditions []metav1.Condition,
	reason string,
	status metav1.ConditionStatus,
) {
	t.Helper()

	resolved := meta.FindStatusCondition(conditions, "ResolvedRefs")
	if resolved == nil || resolved.Status != status || resolved.Reason != reason ||
		resolved.ObservedGeneration != backend.GetGeneration() {
		t.Errorf("%T %s ResolvedRefs = %+v, want %s/%s at generation %d",
			backend, backend.GetName(), resolved, status, reason, backend.GetGeneration())
	}

	if other := meta.FindStatusCondition(conditions, "Other"); other == nil || other.Reason != "Preserved" {
		t.Errorf("%T %s Other condition = %+v, want Preserved", backend, backend.GetName(), other)
	}
}

func TestMCPRoutePublishesHealthyTargetsWithUnresolvedSiblings(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fixtures := authenticatedFixtures()
		first := fixtures.mcpBackends.Items[0].DeepCopy()
		second := first.DeepCopy()
		second.Name = "jira-service"
		second.Spec.Path = new("/jira")
		second.Spec.BackendRef.Name = "jira-network"
		second.Spec.SecurityPolicy.APIKey.SecretRef.Name = "jira-key"
		network := fixtures.backends.Items[0].DeepCopy()
		network.Name = "jira-network"
		secret := fixtures.secrets.Items[0].DeepCopy()
		secret.Name = "jira-key"
		fixtures.backends.Items = append(fixtures.backends.Items, *network)
		fixtures.secrets.Items = append(fixtures.secrets.Items, *secret)
		fixtures.mcpBackends.Items = append(fixtures.mcpBackends.Items, *second)
		route := &fixtures.mcpRoutes.Items[0]
		route.Generation, route.UID = 4, "aggregate"
		route.Spec.BackendRefs = []gatewayv1alpha1.MCPBackendReference{
			{Name: first.Name, ToolPrefix: "github", Tools: []string{"search"}},
			{Name: second.Name, ToolPrefix: "jira"},
		}

		source, producers := newCompilationTestSource(t, fixtures)
		startCompilationTestSource(t, source)
		synctest.Wait()
		apiClient := aiResourceClient(t, fixtures)
		reconciler := New(apiClient, aiPublisherStub{
			publisherFunc: func(context.Context, dataplane.Config) error { return nil },
			publishAI:     func(context.Context, aidataplane.Config) error { return nil },
		})
		reconciler.sources = source

		check := func(reason string, endpoint bool) *aidataplanev1.Resource {
			t.Helper()
			if _, err := reconciler.Reconcile(t.Context(), sharedRequest()); err != nil {
				t.Fatalf("Reconcile(%s): %v", reason, err)
			}

			resource := compiledAIResources(t, source.readPublication())["mcp/team-a/tools"]
			targets := resource.GetMcpRoute().GetTargets()
			if len(targets) != 2 || targets[0].ToolPrefix != "github" || targets[1].ToolPrefix != "jira" ||
				!slices.Equal(targets[0].AllowedTools, []string{"search"}) || targets[0].GetEndpoint() == nil {
				t.Fatalf("MCP targets = %v, want ordered github/jira and healthy github endpoint", targets)
			}

			if (targets[1].GetEndpoint() != nil) != endpoint || (targets[1].GetUnavailable() != nil) == endpoint {
				t.Errorf("jira endpoint presence = %t, want %t", targets[1].GetEndpoint() != nil, endpoint)
			}

			if endpoint && (targets[1].GetEndpoint().GetBackendPath() != "/jira" ||
				targets[1].GetEndpoint().GetTargetName() == targets[0].GetEndpoint().GetTargetName()) {
				t.Error("jira target did not preserve its own path and network target")
			}

			var stored gatewayv1alpha1.MCPRoute
			if err := apiClient.Get(t.Context(), client.ObjectKeyFromObject(route), &stored); err != nil {
				t.Fatalf("get MCPRoute: %v", err)
			}

			if len(stored.Status.Parents) != 1 {
				t.Fatalf("MCPRoute parent statuses = %v, want one", stored.Status.Parents)
			}

			condition := meta.FindStatusCondition(stored.Status.Parents[0].Conditions, "ResolvedRefs")
			if condition == nil || condition.Reason != reason || condition.ObservedGeneration != route.Generation ||
				(condition.Status == metav1.ConditionTrue) != (reason == "ResolvedRefs") {
				t.Errorf("MCPRoute ResolvedRefs = %+v, want reason %s for generation %d", condition, reason, route.Generation)
			} else if reason != "ResolvedRefs" && !strings.Contains(condition.Message, second.Name) {
				t.Errorf("MCPRoute ResolvedRefs message = %q, want affected backend %q", condition.Message, second.Name)
			}

			return resource
		}

		initial := check("ResolvedRefs", true)
		secretEvents := producers[reflect.TypeFor[*corev1.Secret]()]
		secretEvents.Delete(secret)
		synctest.Wait()
		withoutSecret := check("SecretNotFound", true)
		if !proto.Equal(withoutSecret, initial) || compiledAIResources(t, source.readPublication())["authentication/team-a/jira-key"] != nil {
			t.Error("credential deletion changed the MCP route resource or kept the missing Authentication")
		}

		networkEvents := producers[reflect.TypeFor[*gatewayv1alpha1.Backend]()]
		invalid := secret.DeepCopy()
		invalid.Type = corev1.SecretTypeTLS
		secretEvents.Add(invalid)
		synctest.Wait()
		check("InvalidSecret", true)

		secretEvents.Modify(secret)
		networkEvents.Delete(network)
		synctest.Wait()
		check("BackendNotFound", false)

		mcpEvents := producers[reflect.TypeFor[*gatewayv1alpha1.MCPBackend]()]
		networkEvents.Add(network)
		mcpEvents.Delete(second)
		synctest.Wait()
		check("MCPBackendNotFound", false)

		mcpEvents.Add(second)
		synctest.Wait()
		check("ResolvedRefs", true)
	})
}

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
