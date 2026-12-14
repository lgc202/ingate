package gateway

import (
	"context"
	"maps"
	"path"
	"reflect"
	"slices"
	"sync"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/util/workqueue"
	"sigs.k8s.io/controller-runtime/pkg/cache"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/event"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
	"sigs.k8s.io/controller-runtime/pkg/source"

	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
)

// compilationSource 通过 Manager 的 Informer 收集不可变投影。共用锁只保护事件登记和快照读取。
type compilationSource struct {
	mu           sync.Mutex
	watches      []source.SyncingSource
	gateways     map[string]*gatewayv1alpha1.Gateway
	httpRoutes   map[string]*httpRoute
	backends     map[string]*networkBackend
	aiBackends   map[string]*modelBackend
	modelRoutes  map[string]*modelRoute
	mcpRoutes    map[string]*mcpRoute
	mcpBackends  map[string]*mcpBackend
	secrets      map[string]*credentialSecret
	consumers    map[string]*gatewayv1alpha1.Consumer
	consumerKeys map[string]*compiledConsumerKey
}

type topologySnapshot struct {
	gateways    []*gatewayv1alpha1.Gateway
	httpRoutes  []*httpRoute
	backends    map[string]*networkBackend
	aiBackends  []*modelBackend
	modelRoutes []*modelRoute
	mcpRoutes   []*mcpRoute
	mcpBackends []*mcpBackend
	secrets     map[string]*credentialSecret
}

func newCompilationSource(resourceCache cache.Cache) *compilationSource {
	s := &compilationSource{
		gateways:     make(map[string]*gatewayv1alpha1.Gateway),
		httpRoutes:   make(map[string]*httpRoute),
		backends:     make(map[string]*networkBackend),
		aiBackends:   make(map[string]*modelBackend),
		modelRoutes:  make(map[string]*modelRoute),
		mcpRoutes:    make(map[string]*mcpRoute),
		mcpBackends:  make(map[string]*mcpBackend),
		secrets:      make(map[string]*credentialSecret),
		consumers:    make(map[string]*gatewayv1alpha1.Consumer),
		consumerKeys: make(map[string]*compiledConsumerKey),
	}
	s.watches = []source.SyncingSource{
		watchResource(&s.mu, resourceCache, &gatewayv1alpha1.Gateway{}, s.gateways, projectGateway, topologyRequest),
		watchResource(&s.mu, resourceCache, &gatewayv1alpha1.HTTPRoute{}, s.httpRoutes, compileHTTPRoute, topologyRequest),
		watchResource(&s.mu, resourceCache, &gatewayv1alpha1.Backend{}, s.backends, compileNetworkBackend, backendRequest),
		watchResource(&s.mu, resourceCache, &gatewayv1alpha1.AIBackend{}, s.aiBackends, compileModelBackend, topologyRequest),
		watchResource(&s.mu, resourceCache, &gatewayv1alpha1.ModelRoute{}, s.modelRoutes, compileModelRoute, topologyRequest),
		watchResource(&s.mu, resourceCache, &gatewayv1alpha1.MCPRoute{}, s.mcpRoutes, compileMCPRoute, topologyRequest),
		watchResource(&s.mu, resourceCache, &gatewayv1alpha1.MCPBackend{}, s.mcpBackends, compileMCPBackend, topologyRequest),
		watchResource(&s.mu, resourceCache, &corev1.Secret{}, s.secrets, compileCredentialSecret, topologyRequest),
		watchResource(&s.mu, resourceCache, &gatewayv1alpha1.Consumer{}, s.consumers, projectConsumer, consumerRequest),
		watchResource(&s.mu, resourceCache, &gatewayv1alpha1.ConsumerKey{}, s.consumerKeys, compileConsumerKey, consumerRequest),
	}

	return s
}

// Start 注册所有 Kind，保留 controller-runtime 的初始回放和取消语义。
func (s *compilationSource) Start(ctx context.Context, queue workqueue.TypedRateLimitingInterface[reconcile.Request]) error {
	for _, watch := range s.watches {
		if err := watch.Start(ctx, queue); err != nil {
			return err
		}
	}

	return nil
}

// WaitForSync 等待每个 Kind 的事件处理器完成初始回放。
func (s *compilationSource) WaitForSync(ctx context.Context) error {
	for _, watch := range s.watches {
		if err := watch.WaitForSync(ctx); err != nil {
			return err
		}
	}

	return ctx.Err()
}

func (s *compilationSource) snapshot() topologySnapshot {
	s.mu.Lock()
	defer s.mu.Unlock()

	return topologySnapshot{
		gateways:    slices.Collect(maps.Values(s.gateways)),
		httpRoutes:  slices.Collect(maps.Values(s.httpRoutes)),
		backends:    maps.Clone(s.backends),
		aiBackends:  slices.Collect(maps.Values(s.aiBackends)),
		modelRoutes: slices.Collect(maps.Values(s.modelRoutes)),
		mcpRoutes:   slices.Collect(maps.Values(s.mcpRoutes)),
		mcpBackends: slices.Collect(maps.Values(s.mcpBackends)),
		secrets:     maps.Clone(s.secrets),
	}
}

func (s *compilationSource) backend(key client.ObjectKey) *networkBackend {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.backends[path.Join(key.Namespace, key.Name)]
}

func (s *compilationSource) activeConsumerKeys() []*compiledConsumerKey {
	s.mu.Lock()
	defer s.mu.Unlock()

	var active []*compiledConsumerKey
	for _, key := range s.consumerKeys {
		if !key.valid {
			continue
		}

		owner := client.ObjectKey{Namespace: key.key.Namespace, Name: key.consumerName}
		consumer := s.consumers[path.Join(owner.Namespace, owner.Name)]
		if consumer != nil && consumer.DeletionTimestamp.IsZero() && consumer.UID == key.consumerUID {
			active = append(active, key)
		}
	}

	return active
}

func (s *compilationSource) activeConsumerRateLimits() []*compiledConsumerRateLimit {
	s.mu.Lock()
	defer s.mu.Unlock()

	var active []*compiledConsumerRateLimit
	for _, consumer := range s.consumers {
		if !consumer.DeletionTimestamp.IsZero() || consumer.UID == "" || consumer.Spec.RateLimit == nil {
			continue
		}

		active = append(active, &compiledConsumerRateLimit{
			namespace:    consumer.Namespace,
			consumerName: consumer.Name,
			consumerUID:  consumer.UID,
			rateLimit:    consumer.Spec.RateLimit,
		})
	}

	return active
}

func watchResource[T client.Object, R any](
	mu *sync.Mutex,
	resourceCache cache.Cache,
	object T,
	objects map[string]*R,
	project func(T) *R,
	requestFor func(*R, *R) reconcile.Request,
) source.SyncingSource {
	update := func(object T, next *R, queue workqueue.TypedRateLimitingInterface[reconcile.Request]) {
		key := path.Join(object.GetNamespace(), object.GetName())
		mu.Lock()
		defer mu.Unlock()

		previous := objects[key]
		if reflect.DeepEqual(previous, next) {
			return
		}

		if next == nil {
			delete(objects, key)
		} else {
			objects[key] = next
		}

		queue.Add(requestFor(previous, next))
	}

	return source.Kind(resourceCache, object, handler.TypedFuncs[T, reconcile.Request]{
		CreateFunc: func(_ context.Context, created event.TypedCreateEvent[T], queue workqueue.TypedRateLimitingInterface[reconcile.Request]) {
			update(created.Object, project(created.Object), queue)
		},
		UpdateFunc: func(_ context.Context, updated event.TypedUpdateEvent[T], queue workqueue.TypedRateLimitingInterface[reconcile.Request]) {
			update(updated.ObjectNew, project(updated.ObjectNew), queue)
		},
		DeleteFunc: func(_ context.Context, deleted event.TypedDeleteEvent[T], queue workqueue.TypedRateLimitingInterface[reconcile.Request]) {
			update(deleted.Object, nil, queue)
		},
	})
}

func topologyRequest[R any](_, _ *R) reconcile.Request {
	return sharedRequest()
}

func consumerRequest[R any](_, _ *R) reconcile.Request {
	return consumerKeysRequest()
}

func backendRequest(previous, next *networkBackend) reconcile.Request {
	if previous != nil && next != nil && previous.uid == next.uid && !previous.deleting && !next.deleting {
		return reconcile.Request{NamespacedName: next.key}
	}

	return sharedRequest()
}

// 运行投影保留引用、排序、删除、转发和状态协调所需的字段，不能写回 API Server。
// Spec 使用生成的深拷贝，避免裁剪展示字段或后续转换修改 Informer 的只读对象。
func projectGateway(gateway *gatewayv1alpha1.Gateway) *gatewayv1alpha1.Gateway {
	spec := gateway.Spec.DeepCopy()
	spec.DisplayName = ""

	return &gatewayv1alpha1.Gateway{ObjectMeta: projectResourceMeta(gateway), Spec: *spec}
}

func projectResourceMeta(resource client.Object) metav1.ObjectMeta {
	meta := projectForwardingMeta(resource)
	// 需要协调状态的运行投影保留实例身份和代次，用于写回前核对。
	meta.UID = resource.GetUID()
	meta.Generation = resource.GetGeneration()

	return meta
}

func projectForwardingMeta(resource client.Object) metav1.ObjectMeta {
	return metav1.ObjectMeta{
		Namespace:         resource.GetNamespace(),
		Name:              resource.GetName(),
		CreationTimestamp: resource.GetCreationTimestamp(),
		DeletionTimestamp: resource.GetDeletionTimestamp().DeepCopy(),
	}
}
