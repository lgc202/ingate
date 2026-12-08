package projection

import (
	"testing"

	"k8s.io/utils/ptr"

	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
)

func TestMCPBackendProjectionPreservesPathAndOptionalPolicy(t *testing.T) {
	backend := &gatewayv1alpha1.MCPBackend{
		Spec: gatewayv1alpha1.MCPBackendSpec{
			BackendRef: gatewayv1alpha1.BackendReference{Name: "tools-network"},
			Path:       ptr.To("/tools/%2F/"),
			SecurityPolicy: &gatewayv1alpha1.UpstreamSecurityPolicy{
				Type: gatewayv1alpha1.UpstreamSecurityPolicyTypeAPIKey,
				APIKey: &gatewayv1alpha1.UpstreamAPIKeyAuth{
					SecretRef: gatewayv1alpha1.LocalSecretReference{Name: "tools-key"},
					Prefix:    ptr.To("Token "),
				},
			},
		},
	}

	got := mcpBackendToMySQL(backend)
	if got.BackendName != "tools-network" || got.Path != "/tools/%2F/" ||
		got.SecurityPolicy == nil || got.SecurityPolicy.APIKey == nil || got.SecurityPolicy.APIKey.SecretName != "tools-key" {
		t.Fatalf("MCPBackend projection = %+v, want network, escaped path and credential reference", got)
	}

	*backend.Spec.SecurityPolicy.APIKey.Prefix = "changed"
	if ptr.Deref(got.SecurityPolicy.APIKey.Prefix, "") != "Token " {
		t.Error("MCPBackend projection did not copy prefix")
	}

	if defaults := mcpBackendToMySQL(&gatewayv1alpha1.MCPBackend{}); defaults.Path != "/mcp" || defaults.SecurityPolicy != nil {
		t.Errorf("empty MCPBackend projection = %+v, want /mcp and nil policy", defaults)
	}
}
