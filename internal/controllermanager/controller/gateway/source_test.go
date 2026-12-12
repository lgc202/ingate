package gateway

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/google/go-cmp/cmp"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	toolscache "k8s.io/client-go/tools/cache"
	informertesting "k8s.io/client-go/tools/cache/testing"
	"k8s.io/client-go/util/workqueue"
	"sigs.k8s.io/controller-runtime/pkg/cache"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
	"sigs.k8s.io/controller-runtime/pkg/source"

	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
)

type resourceSourceCache struct {
	cache.Cache
	informer cache.Informer
}

type replayBlockedInformer struct {
	cache.Informer
	entered chan struct{}
	release <-chan struct{}
	stop    <-chan struct{}
}

type registrationFailedInformer struct {
	cache.Informer
	err error
}

type gatewayWatch struct {
	source.SyncingSource
	objects map[string]*gatewayv1alpha1.Gateway
}

func TestResourceSourceInitialReplay(t *testing.T) {
	tests := []struct {
		name    string
		objects []*gatewayv1alpha1.Gateway
	}{
		{name: "empty"},
		{
			name: "existing object",
			objects: []*gatewayv1alpha1.Gateway{{
				ObjectMeta: metav1.ObjectMeta{Namespace: "team-a", Name: "edge"},
			}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			producer := informertesting.NewFakeControllerSource()
			t.Cleanup(producer.Shutdown)
			for _, object := range tt.objects {
				producer.Add(object)
			}

			informer := toolscache.NewSharedIndexInformer(producer, &gatewayv1alpha1.Gateway{}, 0, nil)
			s := testGatewayWatch(&resourceSourceCache{informer: informer})
			queue := newResourceSourceQueue(t)
			if err := s.Start(t.Context(), queue); err != nil {
				t.Fatalf("Start() error = %v, want nil", err)
			}

			runResourceInformer(t, informer)
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()

			if err := s.WaitForSync(ctx); err != nil {
				t.Fatalf("WaitForSync() error = %v, want nil", err)
			}

			if got := len(s.objects); got != len(tt.objects) {
				t.Errorf("projected.List() length = %d, want %d", got, len(tt.objects))
			}

			if got := queue.Len(); got != len(tt.objects) {
				t.Errorf("initial queue length = %d, want %d", got, len(tt.objects))
			}
		})
	}
}

func TestResourceSourceWaitsForItsHandler(t *testing.T) {
	producer := informertesting.NewFakeControllerSource()
	t.Cleanup(producer.Shutdown)
	producer.Add(&gatewayv1alpha1.Gateway{ObjectMeta: metav1.ObjectMeta{Name: "edge"}})

	informer := toolscache.NewSharedIndexInformer(producer, &gatewayv1alpha1.Gateway{}, 0, nil)
	release := make(chan struct{})
	blocked := &replayBlockedInformer{
		Informer: informer,
		entered:  make(chan struct{}),
		release:  release,
		stop:     t.Context().Done(),
	}
	s := testGatewayWatch(&resourceSourceCache{informer: blocked})
	if err := s.Start(t.Context(), newResourceSourceQueue(t)); err != nil {
		t.Fatalf("Start() error = %v, want nil", err)
	}

	runResourceInformer(t, informer)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()

	select {
	case <-blocked.entered:
	case <-ctx.Done():
		t.Fatal("initial handler was not called")
	}

	if !toolscache.WaitForCacheSync(ctx.Done(), informer.HasSynced) {
		t.Fatal("Informer store did not sync")
	}

	canceled, stop := context.WithCancel(ctx)
	stop()
	if err := s.WaitForSync(canceled); !errors.Is(err, context.Canceled) {
		t.Errorf("WaitForSync(blocked handler) error = %v, want context.Canceled", err)
	}

	close(release)
}

func TestResourceSourceReturnsRegistrationFailure(t *testing.T) {
	cause := errors.New("handler registration unavailable")
	s := testGatewayWatch(&resourceSourceCache{informer: &registrationFailedInformer{err: cause}})
	if err := s.Start(t.Context(), newResourceSourceQueue(t)); err != nil {
		t.Fatalf("Start() error = %v, want asynchronous initialization", err)
	}

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()

	err := s.WaitForSync(ctx)
	if !errors.Is(err, cause) {
		t.Errorf("WaitForSync() error = %v, want wrapped %v", err, cause)
	}
}

func TestResourceSourceNotifiesRuntimeChanges(t *testing.T) {
	tests := []struct {
		name   string
		change func(*gatewayv1alpha1.Gateway)
		queued bool
	}{
		{name: "resource version", change: func(resource *gatewayv1alpha1.Gateway) { resource.ResourceVersion = "2" }},
		{name: "status", change: func(resource *gatewayv1alpha1.Gateway) {
			resource.Status.Conditions = []metav1.Condition{{Type: "Accepted", Status: metav1.ConditionTrue}}
		}},
		{name: "labels", change: func(resource *gatewayv1alpha1.Gateway) { resource.Labels = map[string]string{"team": "a"} }},
		{name: "annotations", change: func(resource *gatewayv1alpha1.Gateway) { resource.Annotations = map[string]string{"note": "updated"} }},
		{name: "finalizers", change: func(resource *gatewayv1alpha1.Gateway) { resource.Finalizers = []string{"example.com/cleanup"} }},
		{name: "display name and generation", change: func(resource *gatewayv1alpha1.Gateway) {
			resource.Spec.DisplayName = "新的展示名称"
			resource.Generation++
		}, queued: true},
		{name: "listener port", change: func(resource *gatewayv1alpha1.Gateway) {
			resource.Spec.Listeners[0].Port = 9090
			resource.Generation++
		}, queued: true},
		{name: "deletion starts", change: func(resource *gatewayv1alpha1.Gateway) {
			resource.DeletionTimestamp = new(metav1.Unix(3, 0))
		}, queued: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				producer := informertesting.NewFakeControllerSource()
				t.Cleanup(producer.Shutdown)
				resource := &gatewayv1alpha1.Gateway{
					ObjectMeta: metav1.ObjectMeta{Namespace: "team-a", Name: "edge", Generation: 1},
					Spec: gatewayv1alpha1.GatewaySpec{
						Listeners: []gatewayv1alpha1.Listener{{Name: "http", Protocol: gatewayv1alpha1.ProtocolHTTP, Port: 8080}},
					},
				}
				producer.Add(resource.DeepCopy())
				informer := toolscache.NewSharedIndexInformer(producer, &gatewayv1alpha1.Gateway{}, 0, nil)
				s := testGatewayWatch(&resourceSourceCache{informer: informer})
				queue := newResourceSourceQueue(t)
				if err := s.Start(t.Context(), queue); err != nil {
					t.Fatalf("Start() error = %v, want nil", err)
				}

				runResourceInformer(t, informer)
				ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
				defer cancel()

				if err := s.WaitForSync(ctx); err != nil {
					t.Fatalf("WaitForSync() error = %v, want nil", err)
				}

				if got := queue.Len(); got != 1 {
					t.Fatalf("initial queue length = %d, want 1", got)
				}

				request, _ := queue.Get()
				queue.Done(request)
				tt.change(resource)

				producer.Modify(resource.DeepCopy())
				synctest.Wait()

				if got := queue.Len() != 0; got != tt.queued {
					t.Errorf("resource update (%s) queued = %t, want %t", tt.name, got, tt.queued)
				}
			})
		})
	}
}

func (c *resourceSourceCache) GetInformer(
	_ context.Context,
	_ client.Object,
	_ ...cache.InformerGetOption,
) (cache.Informer, error) {
	return c.informer, nil
}

func (c *resourceSourceCache) WaitForCacheSync(ctx context.Context) bool {
	return toolscache.WaitForCacheSync(ctx.Done(), c.informer.HasSynced)
}

func (i *replayBlockedInformer) AddEventHandlerWithOptions(
	handler toolscache.ResourceEventHandler,
	options toolscache.HandlerOptions,
) (toolscache.ResourceEventHandlerRegistration, error) {
	return i.Informer.AddEventHandlerWithOptions(toolscache.ResourceEventHandlerDetailedFuncs{
		AddFunc: func(object any, initial bool) {
			close(i.entered)
			select {
			case <-i.release:
				handler.OnAdd(object, initial)
			case <-i.stop:
			}
		},
		UpdateFunc: handler.OnUpdate,
		DeleteFunc: handler.OnDelete,
	}, options)
}

func (i *registrationFailedInformer) AddEventHandlerWithOptions(
	_ toolscache.ResourceEventHandler,
	_ toolscache.HandlerOptions,
) (toolscache.ResourceEventHandlerRegistration, error) {
	return nil, i.err
}

func testGatewayWatch(cache cache.Cache) gatewayWatch {
	objects := make(map[string]*gatewayv1alpha1.Gateway)
	watch := watchResource(new(sync.Mutex), cache, &gatewayv1alpha1.Gateway{}, objects, projectGateway, topologyRequest)

	return gatewayWatch{SyncingSource: &compilationSource{watches: []source.SyncingSource{watch}}, objects: objects}
}

func newResourceSourceQueue(t *testing.T) workqueue.TypedRateLimitingInterface[reconcile.Request] {
	t.Helper()
	queue := workqueue.NewTypedRateLimitingQueue(workqueue.DefaultTypedControllerRateLimiter[reconcile.Request]())
	t.Cleanup(queue.ShutDown)

	return queue
}

func runResourceInformer(t *testing.T, informer toolscache.SharedIndexInformer) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		defer close(done)
		informer.RunWithContext(t.Context())
	}()
	t.Cleanup(func() {
		<-done
	})
}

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

func TestProjectGateway(t *testing.T) {
	resource := &gatewayv1alpha1.Gateway{
		Spec: gatewayv1alpha1.GatewaySpec{
			DisplayName: "对外入口",
			Listeners:   []gatewayv1alpha1.Listener{{Name: "http", Protocol: gatewayv1alpha1.ProtocolHTTP, Port: 8080}},
		},
		Status: gatewayv1alpha1.GatewayStatus{Conditions: []metav1.Condition{{Type: "Accepted"}}},
	}
	want := &gatewayv1alpha1.Gateway{Spec: gatewayv1alpha1.GatewaySpec{
		Listeners: []gatewayv1alpha1.Listener{{Name: "http", Protocol: gatewayv1alpha1.ProtocolHTTP, Port: 8080}},
	}}

	testResourceProjection(t, resource, projectGateway, want, func(gateway *gatewayv1alpha1.Gateway) {
		gateway.Spec.Listeners[0].Port = 9090
	})
}

func TestProjectResourceMetaChanges(t *testing.T) {
	tests := []struct {
		name   string
		change func(*gatewayv1alpha1.Gateway)
		want   bool
	}{
		{name: "resource version", change: func(resource *gatewayv1alpha1.Gateway) { resource.ResourceVersion = "2" }},
		{name: "labels", change: func(resource *gatewayv1alpha1.Gateway) { resource.Labels = map[string]string{"team": "b"} }},
		{name: "annotations", change: func(resource *gatewayv1alpha1.Gateway) { resource.Annotations = map[string]string{"note": "changed"} }},
		{name: "finalizers", change: func(resource *gatewayv1alpha1.Gateway) { resource.Finalizers = []string{"example.com/cleanup"} }},
		{name: "generation", change: func(resource *gatewayv1alpha1.Gateway) { resource.Generation++ }, want: true},
		{name: "identity", change: func(resource *gatewayv1alpha1.Gateway) { resource.UID = "replacement" }, want: true},
		{name: "creation time", change: func(resource *gatewayv1alpha1.Gateway) { resource.CreationTimestamp = metav1.Unix(2, 0) }, want: true},
		{name: "deletion starts", change: func(resource *gatewayv1alpha1.Gateway) { resource.DeletionTimestamp = new(metav1.Unix(3, 0)) }, want: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			previous := &gatewayv1alpha1.Gateway{ObjectMeta: metav1.ObjectMeta{Namespace: "team-a", Name: "edge", Generation: 1}}
			current := previous.DeepCopy()
			tt.change(current)

			got := !cmp.Equal(projectGateway(previous), projectGateway(current))

			if got != tt.want {
				t.Errorf("projectGateway(%s) changed = %t, want %t", tt.name, got, tt.want)
			}
		})
	}
}

func testResourceProjection[T client.Object](
	t *testing.T,
	resource T,
	project func(T) T,
	want T,
	changeSpec func(T),
) {
	t.Helper()
	resource.SetNamespace("team-a")
	resource.SetName("current")
	resource.SetUID("instance")
	resource.SetGeneration(3)
	resource.SetCreationTimestamp(metav1.Unix(1, 0))
	resource.SetDeletionTimestamp(new(metav1.Unix(2, 0)))
	resource.SetResourceVersion("8")
	resource.SetLabels(map[string]string{"team": "a"})
	resource.SetAnnotations(map[string]string{"note": "display only"})
	resource.SetFinalizers([]string{"example.com/cleanup"})
	before := resource.DeepCopyObject()
	want.SetNamespace("team-a")
	want.SetName("current")
	want.SetUID("instance")
	want.SetGeneration(3)
	want.SetCreationTimestamp(metav1.Unix(1, 0))
	want.SetDeletionTimestamp(new(metav1.Unix(2, 0)))

	got := project(resource)

	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("runtime projection mismatch (-want +got):\n%s", diff)
	}

	if diff := cmp.Diff(before, resource); diff != "" {
		t.Errorf("source changed during projection (-want +got):\n%s", diff)
	}

	changeSpec(got)
	got.GetDeletionTimestamp().Time = metav1.Unix(4, 0).Time

	if diff := cmp.Diff(before, resource); diff != "" {
		t.Errorf("source shares mutable projection fields (-want +got):\n%s", diff)
	}

	changed := resource.DeepCopyObject().(T)
	changeSpec(changed)
	if cmp.Equal(project(resource), project(changed)) {
		t.Error("runtime projection after spec change = previous projection, want different")
	}
}
