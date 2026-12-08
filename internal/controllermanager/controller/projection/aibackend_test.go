package projection

import (
	"testing"

	"k8s.io/utils/ptr"

	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
)

func TestAIBackendProjectionCopiesSecurityPolicyPrefix(t *testing.T) {
	backend := &gatewayv1alpha1.AIBackend{
		Spec: gatewayv1alpha1.AIBackendSpec{
			SecurityPolicy: &gatewayv1alpha1.UpstreamSecurityPolicy{
				Type: gatewayv1alpha1.UpstreamSecurityPolicyTypeAPIKey,
				APIKey: &gatewayv1alpha1.UpstreamAPIKeyAuth{
					SecretRef: gatewayv1alpha1.LocalSecretReference{Name: "models-key"},
					Header:    "X-API-Key",
					Prefix:    ptr.To(""),
				},
			},
		},
	}

	policy := aiBackendToMySQL(backend).SecurityPolicy
	if policy == nil || policy.Type != "APIKey" || policy.APIKey == nil || policy.APIKey.SecretName != "models-key" ||
		policy.APIKey.Header != "X-API-Key" || policy.APIKey.Prefix == nil || *policy.APIKey.Prefix != "" {
		t.Fatalf("projected policy = %+v, want X-API-Key with explicit empty prefix", policy)
	}

	*backend.Spec.SecurityPolicy.APIKey.Prefix = "Token "
	if got := *policy.APIKey.Prefix; got != "" {
		t.Errorf("projected prefix after source mutation = %q, want empty string", got)
	}
}
