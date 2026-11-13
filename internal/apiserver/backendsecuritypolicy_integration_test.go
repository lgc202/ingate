//go:build integration

package apiserver

import (
	"testing"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/dynamic"

	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
	gatewayclient "github.com/lgc202/ingate/pkg/generated/clientset/versioned"
)

func TestBackendSecurityPolicyHTTPValidation(t *testing.T) {
	config := startAPIServer(t)
	client, err := gatewayclient.NewForConfig(config)
	if err != nil {
		t.Fatalf("create Gateway client: %v", err)
	}

	resources := client.GatewayV1alpha1().BackendSecurityPolicies("team-a")
	policy := &gatewayv1alpha1.BackendSecurityPolicy{
		ObjectMeta: metav1.ObjectMeta{Name: "provider-auth"},
		Spec: gatewayv1alpha1.BackendSecurityPolicySpec{
			TargetRefs: []gatewayv1alpha1.LocalPolicyTargetReference{{
				Group: gatewayv1alpha1.GroupName, Kind: "AIBackend", Name: "missing-model",
			}},
			Type: gatewayv1alpha1.BackendSecurityPolicyTypeAPIKey,
			APIKey: &gatewayv1alpha1.BackendSecurityPolicyAPIKey{
				SecretRef: gatewayv1alpha1.LocalSecretReference{Name: "missing-key"},
			},
		},
	}

	created, err := resources.Create(t.Context(), policy, metav1.CreateOptions{})
	if err != nil {
		t.Fatalf("Create(policy with unresolved references): %v", err)
	}

	if created.Namespace != "team-a" || created.Spec.APIKey.SecretRef.Name != "missing-key" {
		t.Error("typed policy client lost namespace or Secret reference")
	}

	invalid := created.DeepCopy()
	invalid.Status.Conditions = []metav1.Condition{{
		Type: "Accepted", Status: metav1.ConditionTrue, Reason: "Accepted",
		Message: "test condition", ObservedGeneration: created.Generation + 1,
		LastTransitionTime: metav1.Now(),
	}}
	if _, err := resources.UpdateStatus(t.Context(), invalid, metav1.UpdateOptions{}); !apierrors.IsInvalid(err) {
		t.Errorf("UpdateStatus(policy with future generation) error = %v, want Invalid", err)
	}

	dynamicClient, err := dynamic.NewForConfig(config)
	if err != nil {
		t.Fatalf("create dynamic policy client: %v", err)
	}

	dynamicResources := dynamicClient.Resource(gatewayv1alpha1.SchemeGroupVersion.WithResource("backendsecuritypolicies")).Namespace("team-a")
	for _, tt := range []struct {
		name   string
		mutate func(map[string]any)
	}{
		{
			name: "cross-namespace-secret",
			mutate: func(spec map[string]any) {
				spec["apiKey"].(map[string]any)["secretRef"].(map[string]any)["namespace"] = "team-b"
			},
		},
		{
			name: "cross-namespace-target",
			mutate: func(spec map[string]any) {
				spec["targetRefs"].([]any)[0].(map[string]any)["namespace"] = "team-b"
			},
		},
		{
			name: "inline-key",
			mutate: func(spec map[string]any) {
				spec["apiKey"].(map[string]any)["inline"] = "test-inline-key"
			},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			body, err := runtime.DefaultUnstructuredConverter.ToUnstructured(policy)
			if err != nil {
				t.Fatalf("convert policy request: %v", err)
			}

			resource := &unstructured.Unstructured{Object: body}
			resource.SetAPIVersion(gatewayv1alpha1.SchemeGroupVersion.String())
			resource.SetKind("BackendSecurityPolicy")
			resource.SetName(tt.name)
			tt.mutate(body["spec"].(map[string]any))

			_, err = dynamicResources.Create(t.Context(), resource, metav1.CreateOptions{FieldValidation: metav1.FieldValidationStrict})
			if !apierrors.IsBadRequest(err) {
				t.Errorf("strict Create(policy) error = %v, want BadRequest", err)
			}
		})
	}
}
