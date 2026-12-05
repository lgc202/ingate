package gateway

import (
	"strings"
	"testing"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	aidataplanev1 "github.com/lgc202/ingate/api/aidataplane/v1"
	"github.com/lgc202/ingate/internal/pkg/aidataplane"
	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
)

func TestCompileConsumerKeyFiltersEnabledAndDeleting(t *testing.T) {
	expiresAt := metav1.NewTime(time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC))
	active := &gatewayv1alpha1.ConsumerKey{
		ObjectMeta: metav1.ObjectMeta{Namespace: "team-a", Name: "key-1"},
		Spec: gatewayv1alpha1.ConsumerKeySpec{
			KeyPrefix:     "sk-ig-a8f3k2",
			KeyHash:       "sha256:" + strings.Repeat("a", 64),
			Enabled:       true,
			AllowedModels: []string{"m-b", "m-a"},
			ExpiresAt:     &expiresAt,
		},
	}

	compiled := compileConsumerKey(active)
	if !compiled.valid || compiled.keyHash != strings.Repeat("a", 64) || len(compiled.allowedModels) != 2 || compiled.allowedModels[0] != "m-a" {
		t.Fatalf("compileConsumerKey(active) = %+v, want valid sorted key", compiled)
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
		ObjectMeta: metav1.ObjectMeta{Namespace: "team-a", Name: "key-1"},
		Spec: gatewayv1alpha1.ConsumerKeySpec{
			KeyPrefix:     "sk-ig-a8f3k2",
			KeyHash:       "sha256:" + strings.Repeat("a", 64),
			Enabled:       true,
			AllowedModels: []string{"deepseek-test"},
			ExpiresAt:     &expiresAt,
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

	var translation aiResourceTranslation
	snapshot := publication{consumerKeys: []*compiledConsumerKey{key}}
	config := aidataplane.Config{FormatVersion: aidataplane.FormatVersionV1}

	first, err := translation.compile(snapshot, config)
	if err != nil {
		t.Fatalf("compile(active key) error = %v, want nil", err)
	}

	if len(first.resources) != 1 {
		t.Fatalf("compile(active key) resources = %d, want 1", len(first.resources))
	}

	got := first.resources[0].GetConsumerKey()
	if first.resources[0].GetName() != "consumer-key/team-a/key-1" ||
		got.GetNamespace() != "team-a" ||
		got.GetKeyHash() != strings.Repeat("a", 64) ||
		!got.GetExpiresAt().AsTime().Equal(expiresAt.Time) {
		t.Errorf("compiled ConsumerKey resource = %+v, want team-a key-1 hash and expiry", first.resources[0])
	}

	// Same key reuses cached protobuf pointer.
	second, err := first.compile(snapshot, config)
	if err != nil || second.resources[0] != first.resources[0] {
		t.Errorf("unchanged ConsumerKey was not reused from translation cache")
	}

	// Removing key removes it from compiled resources.
	empty, err := second.compile(publication{}, config)
	if err != nil || len(empty.resources) != 0 {
		t.Errorf("compile(removed key) = (%d, %v), want 0 resources", len(empty.resources), err)
	}

	// Toggling requireConsumerAuth invalidates ModelRule cache.
	routeNoAuth := *route
	routeNoAuth.requireConsumerAuth = false
	srcAuth := aiResourceSource{model: route, ruleIndex: 0, resource: &aidataplanev1.Resource{Name: "model/team-a/route-1/rule/0"}}
	srcNoAuth := aiResourceSource{model: &routeNoAuth, ruleIndex: 0}
	if srcNoAuth.same(srcAuth) {
		t.Error("aiResourceSource.same() ignored requireConsumerAuth change")
	}
}
