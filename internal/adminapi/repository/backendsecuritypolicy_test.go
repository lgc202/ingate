package repository

import (
	"errors"
	"testing"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	clienttesting "k8s.io/client-go/testing"

	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
	clientfake "github.com/lgc202/ingate/pkg/generated/clientset/versioned/fake"
)

func TestBackendSecurityPolicyUpdatePreservesMetadataAndStatus(t *testing.T) {
	original := backendSecurityPolicyFixture()
	client := clientfake.NewSimpleClientset(original)
	r := NewBackendSecurityPolicy(client.GatewayV1alpha1())
	next := original.DeepCopy()
	next.Spec.APIKey.SecretRef.Name = "replacement"
	next.Annotations = nil
	next.Status.Conditions = nil

	updated, err := r.Update(t.Context(), next)
	if err != nil {
		t.Fatalf("Update(policy with replacement reference): %v", err)
	}

	if updated.Spec.APIKey == nil || len(updated.Spec.TargetRefs) != 1 || len(updated.Conditions) != 1 {
		t.Fatalf("Update(policy) = %+v, want a credential reference, one target and one Condition", updated)
	}

	if updated.Spec.APIKey.SecretRef.Name != "replacement" || updated.Conditions[0].Reason != "Conflicted" {
		t.Errorf("Update(policy) = %+v, want replacement reference and retained Conditions", updated)
	}

	stored, err := client.GatewayV1alpha1().BackendSecurityPolicies("team-a").Get(t.Context(), "policy", metav1.GetOptions{})
	if err != nil {
		t.Fatalf("Get(saved policy): %v", err)
	}

	if stored.UID != original.UID || stored.Annotations["owner"] != "retained" {
		t.Error("Update(policy) lost existing object identity or annotations")
	}

	next.Spec.APIKey.SecretRef.Name = "caller-mutated"
	updated.Spec.TargetRefs[0].Name = "response-mutated"
	updated.Conditions[0].Reason = "response-mutated"

	stored, err = client.GatewayV1alpha1().BackendSecurityPolicies("team-a").Get(t.Context(), "policy", metav1.GetOptions{})
	if err != nil {
		t.Fatalf("Get(saved policy after caller mutation): %v", err)
	}

	if stored.Spec.APIKey == nil || len(stored.Spec.TargetRefs) != 1 || len(stored.Status.Conditions) != 1 ||
		stored.Spec.APIKey.SecretRef.Name != "replacement" || stored.Spec.TargetRefs[0].Name != "model" || stored.Status.Conditions[0].Reason != "Conflicted" {
		t.Error("Update(policy) shared mutable Spec or Conditions across its boundary")
	}
}

func TestBackendSecurityPolicyVersionConflicts(t *testing.T) {
	for _, version := range []string{"stale", "7"} {
		t.Run(version, func(t *testing.T) {
			original := backendSecurityPolicyFixture()
			client := clientfake.NewSimpleClientset(original)
			cause := apierrors.NewConflict(gatewayv1alpha1.SchemeGroupVersion.WithResource("backendsecuritypolicies").GroupResource(), original.Name, nil)
			updates := 0
			client.PrependReactor("update", "backendsecuritypolicies", func(clienttesting.Action) (bool, runtime.Object, error) {
				updates++

				return true, nil, cause
			})
			r := NewBackendSecurityPolicy(client.GatewayV1alpha1())
			next := original.DeepCopy()
			next.ResourceVersion = version

			_, err := r.Update(t.Context(), next)
			if !errors.Is(err, ErrConflict) {
				t.Errorf("Update(version=%q) error = %v, want Conflict", version, err)
			}

			if version == "stale" && updates != 0 {
				t.Error("Update(stale version) reached the write operation")
			}

			if version == "7" && (updates != 1 || !errors.Is(err, cause)) {
				t.Errorf("Update(concurrent change) writes = %d, error = %v, want one write and retained cause", updates, err)
			}
		})
	}
}

func TestBackendSecurityPolicyListAndDeleteAreScoped(t *testing.T) {
	original := backendSecurityPolicyFixture()
	client := clientfake.NewSimpleClientset(original)
	client.PrependReactor("list", "backendsecuritypolicies", func(action clienttesting.Action) (bool, runtime.Object, error) {
		options := action.(clienttesting.ListActionImpl).GetListOptions()
		if action.GetNamespace() != "team-a" || options.Limit != 5 || options.Continue != "previous" {
			t.Errorf("List(policy) Namespace = %q, options = %+v, want team-a with limit and continue", action.GetNamespace(), options)
		}

		return true, &gatewayv1alpha1.BackendSecurityPolicyList{
			ListMeta: metav1.ListMeta{Continue: "next"},
			Items:    []gatewayv1alpha1.BackendSecurityPolicy{*original},
		}, nil
	})
	deletes := 0
	client.PrependReactor("delete", "backendsecuritypolicies", func(action clienttesting.Action) (bool, runtime.Object, error) {
		deletes++
		options := action.(clienttesting.DeleteAction).GetDeleteOptions()
		if options.Preconditions == nil ||
			options.Preconditions.UID == nil || *options.Preconditions.UID != original.UID ||
			options.Preconditions.ResourceVersion == nil || *options.Preconditions.ResourceVersion != original.ResourceVersion {
			t.Error("Delete(policy) omitted UID or version preconditions")
		}

		return true, nil, nil
	})
	r := NewBackendSecurityPolicy(client.GatewayV1alpha1())

	page, err := r.List(t.Context(), BackendSecurityPolicyListParams{Namespace: "team-a", PageSize: 5, PageToken: "previous"})
	if err != nil || len(page.Items) != 1 || page.Items[0].Name != "policy" || page.NextPageToken != "next" {
		t.Errorf("List(policy page) = (%+v, %v), want policy and next cursor", page, err)
	}

	if _, err := r.Get(t.Context(), "team-b", "policy"); !errors.Is(err, ErrNotFound) {
		t.Errorf("Get(policy in wrong Namespace) error = %v, want NotFound", err)
	}

	if err := r.Delete(t.Context(), "team-b", "policy"); !errors.Is(err, ErrNotFound) || deletes != 0 {
		t.Errorf("Delete(policy in wrong Namespace) error = %v, deletes = %d, want NotFound and zero deletes", err, deletes)
	}

	if err := r.Delete(t.Context(), "team-a", "policy"); err != nil || deletes != 1 {
		t.Errorf("Delete(policy) error = %v, deletes = %d, want nil and one delete", err, deletes)
	}
}

func backendSecurityPolicyFixture() *gatewayv1alpha1.BackendSecurityPolicy {
	return &gatewayv1alpha1.BackendSecurityPolicy{
		ObjectMeta: metav1.ObjectMeta{
			Namespace:       "team-a",
			Name:            "policy",
			UID:             "instance",
			ResourceVersion: "7",
			Generation:      3,
			Annotations:     map[string]string{"owner": "retained"},
		},
		Spec: gatewayv1alpha1.BackendSecurityPolicySpec{
			TargetRefs: []gatewayv1alpha1.LocalPolicyTargetReference{{Group: gatewayv1alpha1.GroupName, Kind: "AIBackend", Name: "model"}},
			Type:       gatewayv1alpha1.BackendSecurityPolicyTypeAPIKey,
			APIKey:     &gatewayv1alpha1.BackendSecurityPolicyAPIKey{SecretRef: gatewayv1alpha1.LocalSecretReference{Name: "credential"}},
		},
		Status: gatewayv1alpha1.BackendSecurityPolicyStatus{
			Conditions: []metav1.Condition{{
				Type:               "Accepted",
				Status:             metav1.ConditionFalse,
				ObservedGeneration: 2,
				Reason:             "Conflicted",
				Message:            "multiple policies",
			}},
		},
	}
}
