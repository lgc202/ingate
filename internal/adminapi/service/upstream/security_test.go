package upstream

import (
	"errors"
	"strings"
	"testing"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	corefake "k8s.io/client-go/kubernetes/fake"
	clienttesting "k8s.io/client-go/testing"

	"github.com/lgc202/ingate/internal/adminapi/repository"
	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
)

func TestCredentialStatusUsesCurrentResolvedRefs(t *testing.T) {
	for _, tt := range []struct {
		name       string
		generation int64
		conditions []metav1.Condition
		want       repository.UpstreamCredentialStatus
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

	got := credentialSummary(policy, repository.UpstreamObservation{Generation: 2, Conditions: observed}, repository.CredentialInfo{})
	if got == nil || got.Status != "PENDING" {
		t.Errorf("credential summary (projected config differs) = %+v, want PENDING", got)
	}

	got = credentialSummary(nil, repository.UpstreamObservation{Policy: policy, Generation: 2, Conditions: observed}, repository.CredentialInfo{})
	if got != nil {
		t.Errorf("credential summary (no projected policy) = %+v, want nil", got)
	}
}

func TestResolveAuthenticationClassifiesCredentialReadErrors(t *testing.T) {
	const private = "private API server diagnostic"
	policy := &gatewayv1alpha1.UpstreamSecurityPolicy{
		Type: gatewayv1alpha1.UpstreamSecurityPolicyTypeAPIKey,
		APIKey: &gatewayv1alpha1.UpstreamAPIKeyAuth{
			SecretRef: gatewayv1alpha1.LocalSecretReference{Name: "key"},
		},
	}
	for _, tt := range []struct {
		name        string
		apiError    error
		wantMissing bool
	}{
		{name: "API server outage", apiError: apierrors.NewServiceUnavailable(private)},
		{name: "missing Secret", apiError: apierrors.NewNotFound(schema.GroupResource{Resource: "secrets"}, private), wantMissing: true},
		{name: "invalid Secret", apiError: apierrors.NewBadRequest(private), wantMissing: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			core := corefake.NewSimpleClientset()
			core.PrependReactor("get", "secrets", func(clienttesting.Action) (bool, runtime.Object, error) {
				return true, nil, tt.apiError
			})
			credentials := repository.NewCredential(core.CoreV1(), nil)

			_, err := ResolveAuthentication(t.Context(), credentials, "team-a", policy)
			if !errors.Is(err, tt.apiError) || errors.Is(err, ErrCredentialUnavailable) != tt.wantMissing {
				t.Fatalf("ResolveAuthentication(%s) error = %v, want API cause and credential unavailable = %t",
					tt.name, err, tt.wantMissing)
			}

			if strings.Contains(err.Error(), private) {
				t.Errorf("ResolveAuthentication(%s) error exposed private details: %v", tt.name, err)
			}
		})
	}
}
