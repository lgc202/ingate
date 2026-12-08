package gateway

import (
	"context"
	"reflect"
	"testing"
	"testing/synctest"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/lgc202/ingate/internal/controllermanager/dataplane"
	"github.com/lgc202/ingate/internal/pkg/aidataplane"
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
