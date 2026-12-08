package gateway

import (
	"errors"
	"reflect"
	"testing"
	"testing/synctest"

	"istio.io/istio/pkg/kube/krt"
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
		before := compileTestAITranslation(t, aiResourceTranslation{}, s.readPublication())
		entry := *s.tables.GetKey("gateway/team-a/public/listener/api")
		const authentication = "authentication/team-a/provider-key"
		if before.sources[authentication].resource.GetAuthentication().GetApiKey() != "sk-example" {
			t.Fatal("initial credential resource is missing")
		}

		model := before.sources["model/team-a/coding/rule/0"].resource.GetModelRule().GetTarget()
		if model.GetAuthenticationRef() != authentication || model.GetAuthenticationHeader() != "Authorization" ||
			model.GetAuthenticationPrefix() != "Bearer " {
			t.Error("model target does not carry the shared credential and default Bearer format")
		}

		for _, name := range []string{"mcp/team-a/tools", "mcp/team-a/second-tools"} {
			mcp := before.sources[name].resource.GetMcpRoute().GetTargets()[0].GetEndpoint()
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

		after := compileTestAITranslation(t, before, s.readPublication())
		for name, previous := range before.sources {
			if changed := previous.resource != after.sources[name].resource; changed != (name == authentication) {
				t.Errorf("credential rotation changed resource %q = %t", name, changed)
			}
		}

		if *s.tables.GetKey("gateway/team-a/public/listener/api") != entry {
			t.Error("credential rotation recompiled the entry table")
		}

		if before.sources[authentication].resource.GetAuthentication().GetApiKey() != "sk-example" {
			t.Error("credential rotation mutated the previous resource")
		}

		producers[reflect.TypeFor[*corev1.Secret]()].Delete(secret)
		synctest.Wait()

		removed := compileTestAITranslation(t, after, s.readPublication())
		if _, exists := removed.sources[authentication]; exists {
			t.Error("removed Secret still has an authentication resource")
		}

		for name, previous := range after.sources {
			if name != authentication && removed.sources[name].resource != previous.resource {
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

		compiled := compileTestAITranslation(t, aiResourceTranslation{}, s.readPublication())
		if compiled.sources["model/team-a/coding/rule/0"].resource.GetModelRule().GetUnavailable() == nil {
			t.Error("invalid AIBackend policy did not preserve the model rule as unavailable")
		}

		if compiled.sources["mcp/team-a/tools"].resource.GetMcpRoute().GetTargets()[0].GetUnavailable() == nil {
			t.Error("invalid MCPBackend policy did not preserve the MCP route as unavailable")
		}
	})
}

func TestAuthenticationPublicationWaitsForCurrentDependencies(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fixtures := authenticatedFixtures()
		s, producers := newCompilationTestSource(t, fixtures)
		startCompilationTestSource(t, s)
		synctest.Wait()
		old := s.authentications.List()
		backend := fixtures.aiBackends.Items[0].DeepCopy()
		backend.Spec.SecurityPolicy.APIKey.SecretRef.Name = "new-key"

		producers[reflect.TypeFor[*gatewayv1alpha1.AIBackend]()].Modify(backend)
		synctest.Wait()
		s.authentications = krt.NewStaticCollection(nil, old, krt.WithStop(t.Context().Done()))

		snapshot := s.readPublication()
		if !errors.Is(snapshot.authenticationErr, errCompilationPending) {
			t.Errorf("stale authentication error = %v, want pending", snapshot.authenticationErr)
		}

		if _, err := snapshot.httpConfig(); err != nil {
			t.Errorf("authentication convergence blocked ordinary HTTP: %v", err)
		}
	})
}

func TestMCPBackendDependenciesBlockOnlyAIWhileConverging(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fixtures := authenticatedFixtures()
		s, producers := newCompilationTestSource(t, fixtures)
		startCompilationTestSource(t, s)
		synctest.Wait()
		before := s.readPublication()
		oldAuth := s.mcpAuthentications
		backend := fixtures.mcpBackends.Items[0].DeepCopy()
		backend.Spec.Path = new("/new-stream")
		backend.Spec.SecurityPolicy.APIKey.SecretRef.Name = "replacement"
		oldResults := oldAuth.List()
		producers[reflect.TypeFor[*gatewayv1alpha1.MCPBackend]()].Modify(backend)
		synctest.Wait()
		s.mcpAuthentications = krt.NewStaticCollection(nil, oldResults, krt.WithStop(t.Context().Done()))

		staleAuth := s.readPublication()
		if _, err := staleAuth.aiConfig(); !errors.Is(err, errCompilationPending) {
			t.Errorf("aiConfig(stale MCP authentication) error = %v, want pending", err)
		}

		if _, err := staleAuth.httpConfig(); err != nil {
			t.Errorf("httpConfig(stale MCP authentication) error = %v, want nil", err)
		}

		s.mcpAuthentications = oldAuth
		current := s.readPublication()
		current.tables = before.tables
		current.authenticationErr = s.readBackendDependencies(&current)
		if _, err := current.aiConfig(); !errors.Is(err, errCompilationPending) {
			t.Errorf("aiConfig(stale MCP path) error = %v, want pending", err)
		}

		recovered := compileTestAITranslation(t, aiResourceTranslation{}, s.readPublication())
		mcp := recovered.sources["mcp/team-a/tools"].resource.GetMcpRoute().GetTargets()[0].GetEndpoint()
		if mcp.GetBackendPath() != "/new-stream" || mcp.GetAuthenticationRef() != "authentication/team-a/replacement" {
			t.Error("converged MCP target does not pair the new path and credential reference")
		}
	})
}

func TestAuthenticationAcceptsEquivalentSecretAfterCoalescedRotation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fixtures := authenticatedFixtures()
		s, _ := newCompilationTestSource(t, fixtures)
		startCompilationTestSource(t, s)
		synctest.Wait()
		recreated := compileCredentialSecret(fixtures.secrets.Items[0].DeepCopy())
		s.secrets.projected = krt.NewStaticCollection(nil, []*credentialSecret{recreated}, krt.WithStop(t.Context().Done()))

		snapshot := s.readPublication()
		if _, err := snapshot.aiConfig(); err != nil {
			t.Errorf("aiConfig(equivalent Secret observed after coalesced rotation) error = %v, want nil", err)
		}
	})
}

func TestAuthenticationHeaderAndPrefixChangesUpdateTargets(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fixtures := authenticatedFixtures()
		s, producers := newCompilationTestSource(t, fixtures)
		startCompilationTestSource(t, s)
		synctest.Wait()
		before := compileTestAITranslation(t, aiResourceTranslation{}, s.readPublication())
		model := fixtures.aiBackends.Items[0].DeepCopy()
		mcp := fixtures.mcpBackends.Items[0].DeepCopy()
		model.Spec.SecurityPolicy.APIKey.Prefix = new("Token ")
		mcp.Spec.SecurityPolicy.APIKey.Header = "X-New-Key"
		producers[reflect.TypeFor[*gatewayv1alpha1.AIBackend]()].Modify(model)
		producers[reflect.TypeFor[*gatewayv1alpha1.MCPBackend]()].Modify(mcp)
		synctest.Wait()

		after := compileTestAITranslation(t, before, s.readPublication())

		if got := after.sources["model/team-a/coding/rule/0"].resource.GetModelRule().GetTarget().GetAuthenticationPrefix(); got != "Token " {
			t.Errorf("model authentication prefix after update = %q, want Token", got)
		}

		if got := after.sources["mcp/team-a/tools"].resource.GetMcpRoute().GetTargets()[0].GetEndpoint().GetAuthenticationHeader(); got != "X-New-Key" {
			t.Errorf("MCP authentication header after update = %q, want X-New-Key", got)
		}

		const auth = "authentication/team-a/provider-key"
		if before.sources[auth].resource != after.sources[auth].resource {
			t.Error("format-only update rebuilt the credential resource")
		}
	})
}

func TestStaleEntryCannotRestoreAnonymousDeletedBackend(t *testing.T) {
	for _, tt := range []struct {
		name     string
		deleting bool
	}{
		{name: "deleting", deleting: true},
		{name: "removed"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				fixtures := authenticatedFixtures()
				s, producers := newCompilationTestSource(t, fixtures)
				startCompilationTestSource(t, s)
				synctest.Wait()
				before := s.readPublication()
				backend := fixtures.aiBackends.Items[0].DeepCopy()

				if tt.deleting {
					backend.DeletionTimestamp = new(metav1.Now())
					producers[reflect.TypeFor[*gatewayv1alpha1.AIBackend]()].Modify(backend)
				} else {
					producers[reflect.TypeFor[*gatewayv1alpha1.AIBackend]()].Delete(backend)
				}

				synctest.Wait()
				snapshot := s.readPublication()
				snapshot.tables = before.tables

				compiled := compileTestAITranslation(t, aiResourceTranslation{}, snapshot)
				for _, source := range compiled.sources {
					if rule := source.resource.GetModelRule(); rule != nil && rule.GetUnavailable() == nil {
						t.Error("stale entry restored an anonymous target for a removed backend")
					}
				}
			})
		})
	}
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
