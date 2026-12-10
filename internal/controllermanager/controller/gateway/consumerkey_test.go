package gateway

import (
	"strings"
	"testing"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"

	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
)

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

	input := aiResourceSource{consumerKey: key}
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
	srcAuth := aiResourceSource{model: route, ruleIndex: 0}
	srcNoAuth := aiResourceSource{model: &routeNoAuth, ruleIndex: 0}
	if srcNoAuth.Equal(srcAuth) {
		t.Error("aiResourceSource.same() ignored requireConsumerAuth change")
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
