package gateway

import (
	"reflect"
	"testing"
	"testing/synctest"

	"google.golang.org/protobuf/proto"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
)

func TestAuthenticationTranslationRotatesOneResource(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fixtures := authenticatedFixtures()
		second := fixtures.mcpRoutes.Items[0].DeepCopy()
		second.Name = "second-tools"
		second.Spec.Path = new("/more-tools")
		fixtures.mcpRoutes.Items = append(fixtures.mcpRoutes.Items, *second)
		s, producers := newCompilationTestSource(t, fixtures)
		startCompilationTestSource(t, s)
		synctest.Wait()
		before := compiledAIResources(t, s.readPublication())
		const authentication = "authentication/team-a/provider-key"
		if before[authentication].GetAuthentication().GetApiKey() != "sk-example" {
			t.Fatal("initial credential resource is missing")
		}

		model := before["model/team-a/coding/rule/0"].GetModelRule().GetTarget()
		if model.GetAuthenticationRef() != authentication || model.GetAuthenticationHeader() != "Authorization" ||
			model.GetAuthenticationPrefix() != "Bearer " {
			t.Error("model target does not carry the shared credential and default Bearer format")
		}

		for _, name := range []string{"mcp/team-a/tools", "mcp/team-a/second-tools"} {
			mcp := before[name].GetMcpRoute().GetTargets()[0].GetEndpoint()
			if mcp.GetAuthenticationRef() != authentication || mcp.GetAuthenticationHeader() != "X-API-Key" ||
				mcp.GetAuthenticationPrefix() != "Token " || mcp.GetNetworkBackendName() != "team-a/tools-network" ||
				mcp.GetBackendPath() != "/stream" {
				t.Errorf("MCP target %s does not resolve through the shared MCPBackend and credential", name)
			}
		}

		secret := fixtures.secrets.Items[0].DeepCopy()
		secret.Data["apiKey"] = []byte("sk-rotated")
		producers[reflect.TypeFor[*corev1.Secret]()].Modify(secret)
		synctest.Wait()

		after := compiledAIResources(t, s.readPublication())
		for name, previous := range before {
			if changed := !proto.Equal(previous, after[name]); changed != (name == authentication) {
				t.Errorf("credential rotation changed resource %q = %t", name, changed)
			}
		}

		if before[authentication].GetAuthentication().GetApiKey() != "sk-example" {
			t.Error("credential rotation mutated the previous resource")
		}

		producers[reflect.TypeFor[*corev1.Secret]()].Delete(secret)
		synctest.Wait()

		removed := compiledAIResources(t, s.readPublication())
		if _, exists := removed[authentication]; exists {
			t.Error("removed Secret still has an authentication resource")
		}

		for name, previous := range after {
			if name != authentication && !proto.Equal(removed[name], previous) {
				t.Errorf("Secret deletion changed rule or entry %q instead of preserving its credential reference", name)
			}
		}
	})
}

func TestInvalidAuthenticationPolicyFailsClosed(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fixtures := authenticatedFixtures()
		fixtures.aiBackends.Items[0].Spec.SecurityPolicy.Type = "OAuth2"
		fixtures.mcpBackends.Items[0].Spec.SecurityPolicy.APIKey.Header = "Mcp-Method"
		s, _ := newCompilationTestSource(t, fixtures)
		startCompilationTestSource(t, s)
		synctest.Wait()

		compiled := compiledAIResources(t, s.readPublication())
		if compiled["model/team-a/coding/rule/0"].GetModelRule().GetUnavailable() == nil {
			t.Error("invalid AIBackend policy did not preserve the model rule as unavailable")
		}

		if compiled["mcp/team-a/tools"].GetMcpRoute().GetTargets()[0].GetUnavailable() == nil {
			t.Error("invalid MCPBackend policy did not preserve the MCP route as unavailable")
		}
	})
}

func TestAuthenticationHeaderAndPrefixChangesUpdateTargets(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fixtures := authenticatedFixtures()
		s, producers := newCompilationTestSource(t, fixtures)
		startCompilationTestSource(t, s)
		synctest.Wait()
		before := compiledAIResources(t, s.readPublication())
		model := fixtures.aiBackends.Items[0].DeepCopy()
		mcp := fixtures.mcpBackends.Items[0].DeepCopy()
		model.Spec.SecurityPolicy.APIKey.Prefix = new("Token ")
		mcp.Spec.SecurityPolicy.APIKey.Header = "X-New-Key"
		producers[reflect.TypeFor[*gatewayv1alpha1.AIBackend]()].Modify(model)
		producers[reflect.TypeFor[*gatewayv1alpha1.MCPBackend]()].Modify(mcp)
		synctest.Wait()

		after := compiledAIResources(t, s.readPublication())

		if got := after["model/team-a/coding/rule/0"].GetModelRule().GetTarget().GetAuthenticationPrefix(); got != "Token " {
			t.Errorf("model authentication prefix after update = %q, want Token", got)
		}

		if got := after["mcp/team-a/tools"].GetMcpRoute().GetTargets()[0].GetEndpoint().GetAuthenticationHeader(); got != "X-New-Key" {
			t.Errorf("MCP authentication header after update = %q, want X-New-Key", got)
		}

		const auth = "authentication/team-a/provider-key"
		if !proto.Equal(before[auth], after[auth]) {
			t.Error("format-only update rebuilt the credential resource")
		}
	})
}

func authenticatedFixtures() resourceFixtures {
	fixtures := aiResourceSnapshot()
	policy := &gatewayv1alpha1.UpstreamSecurityPolicy{
		Type: gatewayv1alpha1.UpstreamSecurityPolicyTypeAPIKey,
		APIKey: &gatewayv1alpha1.UpstreamAPIKeyAuth{
			SecretRef: gatewayv1alpha1.LocalSecretReference{Name: "provider-key"},
		},
	}
	fixtures.aiBackends.Items[0].Spec.SecurityPolicy = policy
	mcpPolicy := policy.DeepCopy()
	mcpPolicy.APIKey.Header = "X-API-Key"
	mcpPolicy.APIKey.Prefix = new("Token ")
	fixtures.mcpBackends.Items[0].Spec.SecurityPolicy = mcpPolicy
	fixtures.secrets.Items = []corev1.Secret{{
		ObjectMeta: metav1.ObjectMeta{Namespace: "team-a", Name: "provider-key"},
		Type:       corev1.SecretTypeOpaque,
		Data:       map[string][]byte{"apiKey": []byte("sk-example")},
	}}

	return fixtures
}
