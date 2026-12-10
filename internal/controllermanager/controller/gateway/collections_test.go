package gateway

import (
	"context"
	"fmt"
	"reflect"
	"testing"
	"testing/synctest"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/util/workqueue"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	toolscache "k8s.io/client-go/tools/cache"
	informertesting "k8s.io/client-go/tools/cache/testing"
	"sigs.k8s.io/controller-runtime/pkg/cache"
	"sigs.k8s.io/controller-runtime/pkg/client"

	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
)

type compilationTestCache struct {
	cache.Cache
	informers map[reflect.Type]cache.Informer
}

func TestCompilationSourceInitialSync(t *testing.T) {
	for _, empty := range []bool{true, false} {
		t.Run(fmt.Sprintf("empty=%t", empty), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var fixtures resourceFixtures
				if !empty {
					fixtures = aiResourceSnapshot()
				}

				s, _ := newCompilationTestSource(t, fixtures)
				startCompilationTestSource(t, s)
				synctest.Wait()

				config, err := s.readPublication().aiConfig()
				if err != nil {
					t.Fatalf("aiConfig(initial collections) error = %v, want nil", err)
				}

				if empty && (len(config.Listeners) != 0 || len(config.Backends) != 0 || len(config.NetworkBackends) != 0) {
					t.Errorf("empty source configuration = %+v, want complete empty configuration", config)
				}

				if !empty && (len(config.Listeners) != 1 || len(config.Backends) != 1 || len(config.NetworkBackends) != 2) {
					t.Errorf("initial source configuration = %+v, want listener with model and MCP backends", config)
				}
			})
		})
	}
}

func (c *compilationTestCache) GetInformer(
	_ context.Context,
	object client.Object,
	_ ...cache.InformerGetOption,
) (cache.Informer, error) {
	informer, found := c.informers[reflect.TypeOf(object)]
	if !found {
		return nil, fmt.Errorf("test informer for %T is not registered", object)
	}

	return informer, nil
}

func (c *compilationTestCache) WaitForCacheSync(ctx context.Context) bool {
	var synced []toolscache.InformerSynced
	for _, informer := range c.informers {
		synced = append(synced, informer.HasSynced)
	}

	return toolscache.WaitForCacheSync(ctx.Done(), synced...)
}

func newCompilationTestSource(
	t *testing.T,
	fixtures resourceFixtures,
) (*compilationSource, map[reflect.Type]*informertesting.FakeControllerSource) {
	t.Helper()
	resourceCache := &compilationTestCache{informers: make(map[reflect.Type]cache.Informer)}
	producers := make(map[reflect.Type]*informertesting.FakeControllerSource)
	for _, entry := range []struct {
		object client.Object
		list   client.ObjectList
	}{
		{object: &gatewayv1alpha1.Gateway{}, list: &fixtures.gateways},
		{object: &gatewayv1alpha1.HTTPRoute{}, list: &fixtures.httpRoutes},
		{object: &gatewayv1alpha1.Backend{}, list: &fixtures.backends},
		{object: &gatewayv1alpha1.AIBackend{}, list: &fixtures.aiBackends},
		{object: &gatewayv1alpha1.ModelRoute{}, list: &fixtures.modelRoutes},
		{object: &gatewayv1alpha1.MCPRoute{}, list: &fixtures.mcpRoutes},
		{object: &gatewayv1alpha1.MCPBackend{}, list: &fixtures.mcpBackends},
		{object: &corev1.Secret{}, list: &fixtures.secrets},
		{object: &gatewayv1alpha1.Consumer{}, list: &fixtures.consumers},
		{object: &gatewayv1alpha1.ConsumerKey{}, list: &fixtures.consumerKeys},
	} {
		producer := informertesting.NewFakeControllerSource()
		t.Cleanup(producer.Shutdown)
		objects, err := meta.ExtractList(entry.list)
		if err != nil {
			t.Fatalf("ExtractList(%T) error = %v, want nil", entry.list, err)
		}

		for _, object := range objects {
			producer.Add(object.DeepCopyObject())
		}

		informer := toolscache.NewSharedIndexInformer(producer, entry.object, 0, nil)
		kind := reflect.TypeOf(entry.object)
		resourceCache.informers[kind] = informer
		producers[kind] = producer
		runResourceInformer(t, informer)
	}

	return newCompilationSource(resourceCache), producers
}

func startCompilationTestSource(t *testing.T, s *compilationSource) {
	t.Helper()
	if err := s.Start(t.Context(), newResourceSourceQueue(t)); err != nil {
		t.Fatalf("Start() error = %v, want nil", err)
	}

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()

	if err := s.WaitForSync(ctx); err != nil {
		t.Fatalf("WaitForSync() error = %v, want nil", err)
	}
}

func TestProviderQueuesBackendContentAndConsumerKeysIndependently(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fixtures := aiResourceSnapshot()
		source, producers := newCompilationTestSource(t, fixtures)
		queue := newResourceSourceQueue(t)
		if err := source.Start(t.Context(), queue); err != nil {
			t.Fatalf("start provider: %v", err)
		}

		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		if err := source.WaitForSync(ctx); err != nil {
			t.Fatalf("sync provider: %v", err)
		}

		initial, _ := queue.Get()
		queue.Done(initial)
		if initial != sharedRequest() || queue.Len() != 0 {
			t.Fatalf("initial requests = %v plus %d, want only topology", initial, queue.Len())
		}

		backend := fixtures.backends.Items[0].DeepCopy()
		backend.Spec.Endpoints[0].Address = "192.0.2.50"
		backend.Spec.TLS = &gatewayv1alpha1.BackendTLSSettings{SNI: "upstream.example", WellKnownCACertificates: "System"}
		backends := producers[reflect.TypeFor[*gatewayv1alpha1.Backend]()]
		backends.Modify(backend.DeepCopy())
		synctest.Wait()

		checkNextRequest(t, queue, reconcile.Request{NamespacedName: client.ObjectKeyFromObject(backend)})

		keys := producers[reflect.TypeFor[*gatewayv1alpha1.ConsumerKey]()]
		keys.Add(&gatewayv1alpha1.ConsumerKey{ObjectMeta: metav1.ObjectMeta{Namespace: "team-a", Name: "rotated-key"}})
		synctest.Wait()

		checkNextRequest(t, queue, reconcile.Request{NamespacedName: client.ObjectKey{Name: consumerRequestName}})

		backends.Delete(backend)
		synctest.Wait()

		checkNextRequest(t, queue, sharedRequest())
	})
}

func checkNextRequest(t *testing.T, queue workqueue.TypedRateLimitingInterface[reconcile.Request], want reconcile.Request) {
	t.Helper()

	if got := queue.Len(); got != 1 {
		t.Fatalf("queued requests = %d, want exactly %v", got, want)
	}

	got, _ := queue.Get()
	queue.Done(got)
	if got != want {
		t.Errorf("queued request = %v, want %v", got, want)
	}
}
