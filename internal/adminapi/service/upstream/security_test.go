package upstream

import (
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
)

func TestCredentialStatusUsesCurrentResolvedRefs(t *testing.T) {
	for _, tt := range []struct {
		name       string
		generation int64
		conditions []metav1.Condition
		want       string
	}{
		{name: "unobserved", generation: 2, want: "PENDING"},
		{name: "stale", generation: 2, conditions: []metav1.Condition{{Type: "ResolvedRefs", Status: metav1.ConditionTrue, ObservedGeneration: 1}}, want: "PENDING"},
		{name: "resolved", generation: 2, conditions: []metav1.Condition{{Type: "ResolvedRefs", Status: metav1.ConditionTrue, ObservedGeneration: 2}}, want: "RESOLVED"},
		{name: "network backend missing", generation: 2, conditions: []metav1.Condition{{Type: "ResolvedRefs", Status: metav1.ConditionFalse, ObservedGeneration: 2, Reason: "BackendNotFound"}}, want: "RESOLVED"},
		{name: "missing secret", generation: 2, conditions: []metav1.Condition{{Type: "ResolvedRefs", Status: metav1.ConditionFalse, ObservedGeneration: 2, Reason: "SecretNotFound"}}, want: "INVALID_REF"},
		{name: "invalid secret", generation: 2, conditions: []metav1.Condition{{Type: "ResolvedRefs", Status: metav1.ConditionFalse, ObservedGeneration: 2, Reason: "InvalidSecret"}}, want: "INVALID_REF"},
		{name: "invalid policy", generation: 2, conditions: []metav1.Condition{{Type: "ResolvedRefs", Status: metav1.ConditionFalse, ObservedGeneration: 2, Reason: "InvalidSecurityPolicy"}}, want: "INVALID_REF"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := credentialStatus(tt.generation, tt.conditions); got != tt.want {
				t.Errorf("credential status = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestCredentialSummaryDoesNotAttachCurrentStatusToOtherConfiguration(t *testing.T) {
	policy := &gatewayv1alpha1.UpstreamSecurityPolicy{Type: gatewayv1alpha1.UpstreamSecurityPolicyTypeAPIKey}
	observed := []metav1.Condition{{Type: "ResolvedRefs", Status: metav1.ConditionTrue, ObservedGeneration: 2}}

	got, err := CredentialSummary(t.Context(), nil, "team-a", policy, nil, 2, observed)
	if err != nil || got == nil || got.Status != "PENDING" {
		t.Errorf("credential summary (projected config differs) = %+v, %v, want PENDING", got, err)
	}

	got, err = CredentialSummary(t.Context(), nil, "team-a", nil, policy, 2, observed)
	if err != nil || got != nil {
		t.Errorf("credential summary (no projected policy) = %+v, %v, want nil, nil", got, err)
	}
}
