package gateway

import (
	"reflect"
	"testing"
	"testing/synctest"

	"github.com/google/go-cmp/cmp"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/testing/protocmp"
	"k8s.io/apimachinery/pkg/types"

	aidataplanev1 "github.com/lgc202/ingate/internal/pkg/rpc/gen/aidataplane/v1"
	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
)

func TestAIResourceTranslationPublishesAndWithdrawsRouteGrants(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fixtures := twoEntryFixtures()
		route := &fixtures.modelRoutes.Items[0]
		route.Spec.Authentication = &gatewayv1alpha1.ModelRouteAuthentication{
			Mode: gatewayv1alpha1.ClientAuthModeRequired,
			Grants: []gatewayv1alpha1.ModelRouteGrant{{
				ConsumerName: "client-a",
				Models:       []string{"coding"},
			}},
		}

		source, producers := newCompilationTestSource(t, fixtures)
		startCompilationTestSource(t, source)
		synctest.Wait()

		const authorizationName = "model-authorization/team-a/coding"
		const ruleName = "model/team-a/coding/rule/0"
		before := compiledAIResources(t, source.readPublication())
		want := &aidataplanev1.ModelRouteAuthorization{
			Namespace: "team-a",
			RouteName: "coding",
			Grants: []*aidataplanev1.ModelRouteGrant{{
				ConsumerName: "client-a",
				Models:       []string{"coding"},
			}},
		}
		got := before[authorizationName].GetModelRouteAuthorization()
		if diff := cmp.Diff(want, got, protocmp.Transform()); diff != "" {
			t.Fatalf("route authorization mismatch (-want +got):\n%s", diff)
		}

		route.Spec.Authentication.Grants = nil
		producers[reflect.TypeFor[*gatewayv1alpha1.ModelRoute]()].Modify(route.DeepCopy())
		synctest.Wait()

		after := compiledAIResources(t, source.readPublication())
		if _, found := after[authorizationName]; found {
			t.Error("route authorization still published after removing its last grant")
		}

		if rule := after[ruleName].GetModelRule(); !rule.GetRequireConsumerAuth() {
			t.Errorf("route after withdrawing grants = %v, want protected route", rule)
		}
	})
}

func TestAIResourceTranslationRebindsAndPrunesResources(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fixtures := twoEntryFixtures()
		source, producers := newCompilationTestSource(t, fixtures)
		startCompilationTestSource(t, source)
		synctest.Wait()

		before := compiledAIResources(t, source.readPublication())
		captured := make(map[string]*aidataplanev1.Resource, len(before))
		for name, resource := range before {
			captured[name] = proto.CloneOf(resource)
		}

		model, mcp := &fixtures.modelRoutes.Items[0], &fixtures.mcpRoutes.Items[0]
		model.Spec.ParentRefs[0].SectionName = "ops"
		mcp.Spec.ParentRefs[0].SectionName = "ops"
		producers[reflect.TypeFor[*gatewayv1alpha1.ModelRoute]()].Modify(model.DeepCopy())
		producers[reflect.TypeFor[*gatewayv1alpha1.MCPRoute]()].Modify(mcp.DeepCopy())
		synctest.Wait()

		after := compiledAIResources(t, source.readPublication())

		if after["entry/8080/gateway/team-a/public/listener/api"] != nil ||
			after["entry/9090/gateway/team-a/public/listener/ops"] == nil {
			t.Error("compile(rebind) did not replace the old AI entry with the new one")
		}

		wantRefs := []*aidataplanev1.EntryReference{{Port: 9090, HostName: "gateway/team-a/public/listener/ops"}}
		for name, refs := range map[string][]*aidataplanev1.EntryReference{
			"model": after["model/team-a/coding/rule/0"].GetModelRule().GetEntryRefs(),
			"MCP":   after["mcp/team-a/tools"].GetMcpRoute().GetEntryRefs(),
		} {
			if diff := cmp.Diff(wantRefs, refs, protocmp.Transform()); diff != "" {
				t.Errorf("compile(rebind) %s refs mismatch (-want +got):\n%s", name, diff)
			}
		}

		const modelRule = "model/team-a/coding/rule/0"
		if !proto.Equal(before[modelRule].GetModelRule().GetTargets(), after[modelRule].GetModelRule().GetTargets()) {
			t.Error("compile(rebind) changed the unrelated upstream targets")
		}

		producers[reflect.TypeFor[*gatewayv1alpha1.ModelRoute]()].Delete(model.DeepCopy())
		producers[reflect.TypeFor[*gatewayv1alpha1.MCPRoute]()].Delete(mcp.DeepCopy())
		synctest.Wait()

		cleared := compiledAIResources(t, source.readPublication())

		if len(cleared) != 0 {
			t.Errorf("compile(delete all) resource count = %d, want zero",
				len(cleared))
		}

		if diff := cmp.Diff(captured, before, protocmp.Transform()); diff != "" {
			t.Errorf("compile(rebind and delete) mutated captured resources (-want +got):\n%s", diff)
		}
	})
}

func TestAIResourceTranslationRecoversRemovedBackend(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fixtures := twoEntryFixtures()
		source, producers := newCompilationTestSource(t, fixtures)
		startCompilationTestSource(t, source)
		synctest.Wait()

		before := compiledAIResources(t, source.readPublication())
		backend := &fixtures.backends.Items[0]
		producers[reflect.TypeFor[*gatewayv1alpha1.Backend]()].Delete(backend.DeepCopy())
		synctest.Wait()

		unavailable := compiledAIResources(t, source.readPublication())
		rule := unavailable["model/team-a/coding/rule/0"].GetModelRule()
		if rule.GetUnavailable() == nil || rule.GetTargets() != nil {
			t.Errorf("compile(removed model backend) rule = %v, want unavailable and no model targets", rule)
		}

		backend.Spec.Endpoints[0].Address = "recreated.example.com"
		producers[reflect.TypeFor[*gatewayv1alpha1.Backend]()].Add(backend.DeepCopy())
		synctest.Wait()

		recovered := compiledAIResources(t, source.readPublication())
		targets := recovered["model/team-a/coding/rule/0"].GetModelRule().GetTargets().GetTargets()
		oldTargets := before["model/team-a/coding/rule/0"].GetModelRule().GetTargets().GetTargets()
		if len(targets) != 1 || targets[0].TargetName != oldTargets[0].TargetName {
			t.Errorf("compile(recreated model backend) targets = %v, want unchanged target %q", targets, oldTargets[0].TargetName)
		}

		if !proto.Equal(recovered["mcp/team-a/tools"], before["mcp/team-a/tools"]) {
			t.Error("compile(recreated model backend) replaced the unrelated MCP resource")
		}
	})
}

func TestAIResourceTranslationCompilesRateLimitsAndConsumerUID(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fixtures := twoEntryFixtures()
		fixtures.modelRoutes.Items[0].Spec.RateLimit = &gatewayv1alpha1.RateLimitConfig{
			FailureMode: gatewayv1alpha1.RateLimitFailureModeFailClosed,
			Rules: []gatewayv1alpha1.RateLimitRule{
				{Name: "rpm", Metric: gatewayv1alpha1.RateLimitMetricRequests, Window: gatewayv1alpha1.RateLimitWindowMinute, Limit: 60},
			},
		}
		fixtures.mcpRoutes.Items[0].Spec.RateLimit = &gatewayv1alpha1.RateLimitConfig{
			Rules: []gatewayv1alpha1.RateLimitRule{
				{Name: "rps", Metric: gatewayv1alpha1.RateLimitMetricRequests, Window: gatewayv1alpha1.RateLimitWindowSecond, Limit: 5},
			},
		}

		source, _ := newCompilationTestSource(t, fixtures)
		startCompilationTestSource(t, source)
		synctest.Wait()

		resources := compiledAIResources(t, source.readPublication())
		modelRule := resources["model/team-a/coding/rule/0"].GetModelRule()
		wantModelLimit := &aidataplanev1.RateLimitConfig{
			FailureMode: aidataplanev1.RateLimitFailureMode_RATE_LIMIT_FAILURE_MODE_FAIL_CLOSED,
			Rules: []*aidataplanev1.RateLimitRule{{
				Name:   "rpm",
				Metric: aidataplanev1.RateLimitMetric_RATE_LIMIT_METRIC_REQUESTS,
				Window: aidataplanev1.RateLimitWindow_RATE_LIMIT_WINDOW_MINUTE,
				Limit:  60,
			}},
		}
		if diff := cmp.Diff(wantModelLimit, modelRule.GetRateLimit(), protocmp.Transform()); diff != "" {
			t.Errorf("ModelRule rate limit mismatch (-want +got):\n%s", diff)
		}

		mcpRoute := resources["mcp/team-a/tools"].GetMcpRoute()
		wantMCPLimit := &aidataplanev1.RateLimitConfig{
			FailureMode: aidataplanev1.RateLimitFailureMode_RATE_LIMIT_FAILURE_MODE_FAIL_OPEN,
			Rules: []*aidataplanev1.RateLimitRule{{
				Name:   "rps",
				Metric: aidataplanev1.RateLimitMetric_RATE_LIMIT_METRIC_REQUESTS,
				Window: aidataplanev1.RateLimitWindow_RATE_LIMIT_WINDOW_SECOND,
				Limit:  5,
			}},
		}
		if diff := cmp.Diff(wantMCPLimit, mcpRoute.GetRateLimit(), protocmp.Transform()); diff != "" {
			t.Errorf("MCPRoute rate limit mismatch (-want +got):\n%s", diff)
		}

		consumerKeySrc := aiConsumerKeyResource{
			key: &compiledConsumerKey{
				key:          types.NamespacedName{Namespace: "team-a", Name: "key-1"},
				valid:        true,
				keyHash:      "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
				consumerName: "app-a",
				consumerUID:  "uid-app-a",
			},
		}
		compiledKey, err := consumerKeySrc.Compile("consumer-key/team-a/key-1")
		if err != nil {
			t.Fatalf("Compile(consumerKey) error = %v", err)
		}

		if got := compiledKey.GetConsumerKey().GetConsumerUid(); got != "uid-app-a" {
			t.Errorf("ConsumerKey.ConsumerUid = %q, want uid-app-a", got)
		}

		consumerLimitSrc := aiConsumerRateLimitResource{
			limit: &compiledConsumerRateLimit{
				namespace:    "team-a",
				consumerName: "app-a",
				consumerUID:  "uid-app-a",
				rateLimit:    fixtures.modelRoutes.Items[0].Spec.RateLimit,
			},
		}
		compiledLimit, err := consumerLimitSrc.Compile("consumer-rate-limit/team-a/app-a")
		if err != nil {
			t.Fatalf("Compile(consumerRateLimit) error = %v", err)
		}

		gotLimit := compiledLimit.GetConsumerRateLimit()
		if gotLimit.GetConsumerUid() != "uid-app-a" ||
			cmp.Diff(wantModelLimit, gotLimit.GetRateLimit(), protocmp.Transform()) != "" {
			t.Errorf("ConsumerRateLimit = %+v, want uid-app-a and %+v", gotLimit, wantModelLimit)
		}

		changedLimitSrc := aiConsumerRateLimitResource{
			limit: &compiledConsumerRateLimit{
				namespace:    "team-a",
				consumerName: "app-a",
				consumerUID:  "uid-app-a-recreated",
				rateLimit:    fixtures.modelRoutes.Items[0].Spec.RateLimit,
			},
		}
		if consumerLimitSrc.Equal(changedLimitSrc) {
			t.Error("Equal(recreated consumer UID) = true, want false")
		}
	})
}
