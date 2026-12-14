package gateway

import (
	"reflect"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"google.golang.org/protobuf/proto"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"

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

		model := before["model/team-a/coding/rule/0"].GetModelRule().GetTargets().GetTargets()[0]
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

		if got := after["model/team-a/coding/rule/0"].GetModelRule().GetTargets().GetTargets()[0].GetAuthenticationPrefix(); got != "Token " {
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

func TestCompileConsumerKeyFiltersEnabledAndDeleting(t *testing.T) {
	expiresAt := metav1.NewTime(time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC))
	active := &gatewayv1alpha1.ConsumerKey{
		ObjectMeta: metav1.ObjectMeta{
			Namespace: "team-a", Name: "key-1", OwnerReferences: testConsumerKeyOwner("client-a"),
		},
		Spec: gatewayv1alpha1.ConsumerKeySpec{
			KeyPrefix:    "sk-ig-a8f3k2",
			KeyHash:      "sha256:" + strings.Repeat("a", 64),
			Enabled:      true,
			ConsumerName: "client-a",
			ExpiresAt:    &expiresAt,
		},
	}

	compiled := compileConsumerKey(active)
	if !compiled.valid || compiled.keyHash != strings.Repeat("a", 64) || compiled.consumerName != "client-a" {
		t.Fatalf("compileConsumerKey(active) = %+v, want key for client-a", compiled)
	}

	disabled := active.DeepCopy()
	disabled.Spec.Enabled = false
	if compileConsumerKey(disabled).valid {
		t.Error("compileConsumerKey(disabled) valid = true, want false")
	}

	now := metav1.Now()
	deleting := active.DeepCopy()
	deleting.DeletionTimestamp = &now
	if compileConsumerKey(deleting).valid {
		t.Error("compileConsumerKey(deleting) valid = true, want false")
	}
}

func TestAIResourceTranslationCompilesConsumerKeysAndRequireAuth(t *testing.T) {
	expiresAt := metav1.NewTime(time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC))
	key := compileConsumerKey(&gatewayv1alpha1.ConsumerKey{
		ObjectMeta: metav1.ObjectMeta{
			Namespace: "team-a", Name: "key-1", OwnerReferences: testConsumerKeyOwner("client-a"),
		},
		Spec: gatewayv1alpha1.ConsumerKeySpec{
			KeyPrefix:    "sk-ig-a8f3k2",
			KeyHash:      "sha256:" + strings.Repeat("a", 64),
			Enabled:      true,
			ConsumerName: "client-a",
			ExpiresAt:    &expiresAt,
		},
	})

	route := compileModelRoute(&gatewayv1alpha1.ModelRoute{
		ObjectMeta: metav1.ObjectMeta{
			Namespace:         "team-a",
			Name:              "route-1",
			CreationTimestamp: metav1.NewTime(time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)),
		},
		Spec: gatewayv1alpha1.ModelRouteSpec{
			Authentication: &gatewayv1alpha1.ModelRouteAuthentication{Mode: gatewayv1alpha1.ClientAuthModeRequired},
			ParentRefs:     []gatewayv1alpha1.ParentReference{{Name: "gw-1"}},
			Rules: []gatewayv1alpha1.ModelRouteRule{{
				Matches:     []gatewayv1alpha1.ModelRouteMatch{{Headers: []gatewayv1alpha1.HTTPHeaderMatch{{Name: "x-ai-eg-model", Value: "deepseek-test"}}}},
				BackendRefs: []gatewayv1alpha1.AIBackendReference{{Name: "ai-1"}},
			}},
		},
	})
	if !route.requireConsumerAuth {
		t.Fatal("compileModelRoute(Required).requireConsumerAuth = false, want true")
	}

	input := aiConsumerKeyResource{key: key}
	resource, err := input.Compile("consumer-key/team-a/key-1")
	if err != nil {
		t.Fatalf("compile(active key) error = %v, want nil", err)
	}

	got := resource.GetConsumerKey()
	if resource.GetName() != "consumer-key/team-a/key-1" ||
		got.GetNamespace() != "team-a" || got.GetConsumerName() != "client-a" ||
		got.GetKeyHash() != strings.Repeat("a", 64) ||
		!got.GetExpiresAt().AsTime().Equal(expiresAt.Time) {
		t.Errorf("compiled ConsumerKey resource = %+v, want team-a key-1 hash and expiry", resource)
	}

	// Toggling requireConsumerAuth invalidates ModelRule cache.
	routeNoAuth := *route
	routeNoAuth.requireConsumerAuth = false
	srcAuth := aiModelRuleResource{route: route, ruleIndex: 0}
	srcNoAuth := aiModelRuleResource{route: &routeNoAuth, ruleIndex: 0}
	if srcNoAuth.Equal(srcAuth) {
		t.Error("aiModelRuleResource.Equal() ignored requireConsumerAuth change")
	}
}

func TestPublicationWithdrawsKeysWithoutAnActiveConsumer(t *testing.T) {
	now := metav1.Now()
	active := gatewayv1alpha1.Consumer{ObjectMeta: metav1.ObjectMeta{Namespace: "team-a", Name: "client-a", UID: "client-a-uid"}}
	deleting := gatewayv1alpha1.Consumer{ObjectMeta: metav1.ObjectMeta{
		Namespace: "team-a", Name: "client-b", UID: "client-b-uid", DeletionTimestamp: &now,
	}}
	makeKey := func(namespace, owner string) gatewayv1alpha1.ConsumerKey {
		return gatewayv1alpha1.ConsumerKey{
			ObjectMeta: metav1.ObjectMeta{
				Namespace: namespace, Name: owner + "-key", OwnerReferences: testConsumerKeyOwner(owner),
			},
			Spec: gatewayv1alpha1.ConsumerKeySpec{
				ConsumerName: owner,
				KeyHash:      "sha256:" + strings.Repeat("a", 64),
				Enabled:      true,
			},
		}
	}
	fixtures := resourceFixtures{
		consumers: gatewayv1alpha1.ConsumerList{Items: []gatewayv1alpha1.Consumer{active, deleting}},
		consumerKeys: gatewayv1alpha1.ConsumerKeyList{Items: []gatewayv1alpha1.ConsumerKey{
			makeKey("team-a", "client-a"),
			makeKey("team-b", "client-a"),
			makeKey("team-a", "client-b"),
		}},
	}

	reconciler := &Reconciler{}
	setTestResources(t, reconciler, fixtures)
	result := reconciler.sources.activeConsumerKeys()
	if len(result) != 1 || result[0].ResourceName() != "team-a/client-a-key" {
		t.Fatalf("publication keys = %+v, want only the key of the active consumer", result)
	}

	fixtures.consumers.Items = nil
	setTestResources(t, reconciler, fixtures)
	result = reconciler.sources.activeConsumerKeys()
	if len(result) != 0 {
		t.Fatalf("publication after consumer removal has %d keys, want zero", len(result))
	}

	active.UID = "replacement-uid"
	fixtures.consumers.Items = []gatewayv1alpha1.Consumer{active}
	setTestResources(t, reconciler, fixtures)
	result = reconciler.sources.activeConsumerKeys()
	if len(result) != 0 {
		t.Fatalf("publication for replacement consumer has %d keys, want zero", len(result))
	}
}

func testConsumerKeyOwner(name string) []metav1.OwnerReference {
	return []metav1.OwnerReference{{
		APIVersion: gatewayv1alpha1.SchemeGroupVersion.String(),
		Kind:       "Consumer",
		Name:       name,
		UID:        types.UID(name + "-uid"),
	}}
}
