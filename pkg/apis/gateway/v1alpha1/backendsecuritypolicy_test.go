package v1alpha1

import (
	"testing"

	"github.com/google/go-cmp/cmp"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"

	"github.com/lgc202/ingate/pkg/apis/gateway"
)

func TestBackendSecurityPolicyConversion(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := gateway.AddToScheme(scheme); err != nil {
		t.Fatalf("gateway.AddToScheme() error = %v", err)
	}

	if err := AddToScheme(scheme); err != nil {
		t.Fatalf("AddToScheme() error = %v", err)
	}

	policy := &BackendSecurityPolicy{
		ObjectMeta: metav1.ObjectMeta{Namespace: "team-a", Name: "provider-auth", ResourceVersion: "12", Generation: 3},
		Spec: BackendSecurityPolicySpec{
			TargetRefs: []LocalPolicyTargetReference{{Group: GroupName, Kind: "AIBackend", Name: "provider"}},
			Type:       BackendSecurityPolicyTypeAPIKey,
			APIKey:     &BackendSecurityPolicyAPIKey{SecretRef: LocalSecretReference{Name: "provider-key"}},
		},
		Status: BackendSecurityPolicyStatus{Conditions: []metav1.Condition{{Type: "Accepted", ObservedGeneration: 3}}},
	}

	var internal gateway.BackendSecurityPolicy
	if err := scheme.Convert(policy, &internal, nil); err != nil {
		t.Fatalf("Scheme.Convert(policy to internal) error = %v", err)
	}

	if internal.Spec.Type != gateway.BackendSecurityPolicyTypeAPIKey || internal.Spec.APIKey.SecretRef.Name != "provider-key" {
		t.Error("Scheme.Convert(policy to internal) lost authentication type or Secret reference")
	}

	var roundTrip BackendSecurityPolicy
	if err := scheme.Convert(&internal, &roundTrip, nil); err != nil {
		t.Fatalf("Scheme.Convert(policy to external) error = %v", err)
	}

	if diff := cmp.Diff(policy, &roundTrip); diff != "" {
		t.Errorf("policy conversion round trip mismatch (-want +got):\n%s", diff)
	}
}
