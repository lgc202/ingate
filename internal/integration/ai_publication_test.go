package integration

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"reflect"
	"testing"
	"time"

	discoveryv3 "github.com/envoyproxy/go-control-plane/envoy/service/discovery/v3"
	"github.com/go-logr/logr"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/apimachinery/pkg/watch"
	toolscache "k8s.io/client-go/tools/cache"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/cache"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	ctrlconfig "sigs.k8s.io/controller-runtime/pkg/config"
	"sigs.k8s.io/controller-runtime/pkg/manager"

	aiproxyxds "github.com/lgc202/ingate/internal/aiproxy/xds"
	gatewaycontroller "github.com/lgc202/ingate/internal/controllermanager/controller/gateway"
	"github.com/lgc202/ingate/internal/controllermanager/dataplane/xds"
	"github.com/lgc202/ingate/internal/pkg/aidataplane"
	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
)

// publicationManager 接管原生 Controller 的启动，测试 API 与 Informer 由本地 fixture 提供。
type publicationManager struct {
	ctrl.Manager
	cache    cache.Cache
	runnable manager.Runnable
}

type publicationCache struct {
	cache.Cache
	informers map[reflect.Type]toolscache.SharedIndexInformer
}

func TestReconcileToAIProxyRuntimeOverNativeADS(t *testing.T) {
	modelRoute, mcpRoute, toolsBackend, objects := aiPublicationObjects()
	apiClient := newPublicationClient(t, objects...)
	publisher := xds.NewPublisher("/run/ingate/ingress.sock", "/run/ingate/egress.sock", nil)
	startPublicationController(t, apiClient, publisher)
	connection := newPublicationADSClient(t, publisher)
	loader := aiproxyxds.NewClient(discoveryv3.NewAggregatedDiscoveryServiceClient(connection), "runtime-test", slog.New(slog.NewTextHandler(io.Discard, nil)))
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- loader.Run(ctx) }()
	t.Cleanup(func() {
		cancel()
		if err := <-done; !errors.Is(err, context.Canceled) {
			t.Errorf("Run(native ADS loader) error = %v", err)
		}
	})

	entry := aidataplane.Entry{Port: 8080, HostName: "gateway/team-a/public/listener/api"}
	var previous *aiproxyxds.Snapshot
	if err := wait.PollUntilContextTimeout(ctx, time.Millisecond, 5*time.Second, true, func(context.Context) (bool, error) {
		view, loaded := loader.Snapshot()
		if loaded {
			previous = view
		}

		return loaded, nil
	}); err != nil {
		t.Fatalf("Capture(first native ADS configuration) error = %v", err)
	}

	model, err := previous.ResolveModel(entry, "coding", aiproxyxds.ConsumerCredentials{}, time.Now())
	if err != nil || len(model.Targets) != 1 || model.Targets[0].ModelNameOverride != "code-v2" || model.Targets[0].Schema.Prefix != "/v1" || model.Targets[0].TargetName == "" {
		t.Fatalf("ResolveModel(compiled native ADS) = (%+v, %v), want configured protocol and target", model, err)
	}

	mcp, err := previous.ResolveMCP(entry, "/mcp", nil, time.Now())
	if err != nil || mcp.Targets[0].BackendPath != "/stream" || mcp.Targets[0].TargetName == "" {
		t.Fatalf("ResolveMCP(compiled native ADS) = (%+v, %v), want configured MCP path and target", mcp, err)
	}

	const consumerName = "docs-reader"
	const token = "ads-test-key"
	owners := []metav1.OwnerReference{{
		APIVersion: gatewayv1alpha1.SchemeGroupVersion.String(), Kind: "Consumer",
		Name: consumerName, UID: "docs-reader-uid",
	}}
	consumer := &gatewayv1alpha1.Consumer{
		ObjectMeta: metav1.ObjectMeta{Namespace: "team-a", Name: consumerName, UID: owners[0].UID},
	}
	key := &gatewayv1alpha1.ConsumerKey{
		ObjectMeta: metav1.ObjectMeta{Namespace: "team-a", Name: "docs-key", OwnerReferences: owners},
		Spec: gatewayv1alpha1.ConsumerKeySpec{
			ConsumerName: consumerName,
			KeyHash:      fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(token))),
			Enabled:      true,
		},
	}
	if err := apiClient.Create(ctx, consumer); err != nil {
		t.Fatalf("create Consumer: %v", err)
	}

	if err := apiClient.Create(ctx, key); err != nil {
		t.Fatalf("create ConsumerKey: %v", err)
	}

	authentication := &gatewayv1alpha1.MCPRouteAuthentication{
		Mode:   gatewayv1alpha1.ClientAuthModeRequired,
		Grants: []gatewayv1alpha1.MCPRouteGrant{{ConsumerName: consumerName, Tools: []string{"tools-service__search"}}},
	}

	updatePublishedResource(t, ctx, apiClient, modelRoute, func() {
		modelRoute.Spec.Rules[0].BackendRefs[0].ModelNameOverride = "code-v3"
	})
	updatePublishedResource(t, ctx, apiClient, mcpRoute, func() {
		mcpRoute.Spec.Authentication = authentication
	})

	authorization := []string{"Bearer " + token}
	if err := wait.PollUntilContextTimeout(ctx, time.Millisecond, 5*time.Second, true, func(context.Context) (bool, error) {
		view, _ := loader.Snapshot()
		now := time.Now()
		current, modelErr := view.ResolveModel(entry, "coding", aiproxyxds.ConsumerCredentials{}, now)
		_, noKeyErr := view.ResolveMCP(entry, "/mcp", nil, now)
		withKey, keyErr := view.ResolveMCP(entry, "/mcp", authorization, now)

		modelUpdated := modelErr == nil && len(current.Targets) == 1 && current.Targets[0].ModelNameOverride == "code-v3" && current.Targets[0].TargetName != model.Targets[0].TargetName
		grantApplied := errors.Is(noKeyErr, aiproxyxds.ErrConsumerUnauthorized) && keyErr == nil &&
			withKey.Targets[0].TargetName == mcp.Targets[0].TargetName && withKey.AllowsConsumerTool("tools-service__search") && !withKey.AllowsConsumerTool("tools-service__write")

		return modelUpdated && grantApplied, nil
	}); err != nil {
		t.Fatalf("wait for native ADS update of model and MCP grant: %v", err)
	}

	if retained, err := previous.ResolveModel(entry, "coding", aiproxyxds.ConsumerCredentials{}, time.Now()); err != nil || len(retained.Targets) != 1 || retained.Targets[0] != model.Targets[0] {
		t.Errorf("ResolveModel(captured before update) = (%+v, %v), want unchanged %+v", retained, err, model)
	}

	if retained, err := previous.ResolveMCP(entry, "/mcp", nil, time.Now()); err != nil || retained.Targets[0].TargetName != mcp.Targets[0].TargetName {
		t.Errorf("ResolveMCP(captured before update) = (%+v, %v), want unchanged %+v", retained, err, mcp)
	}

	docs := toolsBackend.DeepCopy()
	docs.ObjectMeta = metav1.ObjectMeta{Namespace: "team-a", Name: "docs-service"}
	docs.Spec.Path = new("/docs")
	if err := apiClient.Create(ctx, docs); err != nil {
		t.Fatalf("create second MCP backend: %v", err)
	}

	updatePublishedResource(t, ctx, apiClient, mcpRoute, func() {
		mcpRoute.Spec.BackendRefs = append(mcpRoute.Spec.BackendRefs, gatewayv1alpha1.MCPBackendReference{Name: docs.Name, ToolPrefix: "docs"})
	})

	if err := wait.PollUntilContextTimeout(ctx, time.Millisecond, 5*time.Second, true, func(context.Context) (bool, error) {
		view, _ := loader.Snapshot()
		expanded, err := view.ResolveMCP(entry, "/mcp", authorization, time.Now())
		if err != nil || len(expanded.Targets) != 2 {
			return false, nil
		}

		original, originalFound := expanded.TargetForPrefix("tools-service")
		added, docsFound := expanded.TargetForPrefix("docs")

		return originalFound && docsFound && original.TargetName == mcp.Targets[0].TargetName &&
			added.BackendPath == "/docs" && expanded.AllowsConsumerTool("tools-service__search") &&
			!expanded.AllowsConsumerTool("docs__search"), nil
	}); err != nil {
		t.Fatalf("adding a second MCP backend changed existing tool routing or authorization: %v", err)
	}

	updatePublishedResource(t, ctx, apiClient, mcpRoute, func() {
		mcpRoute.Spec.Authentication.Grants[0].Tools = []string{"tools-service__read"}
	})

	if err := wait.PollUntilContextTimeout(ctx, time.Millisecond, 5*time.Second, true, func(context.Context) (bool, error) {
		view, _ := loader.Snapshot()
		resolved, err := view.ResolveMCP(entry, "/mcp", authorization, time.Now())

		return err == nil && resolved.AllowsConsumerTool("tools-service__read") && !resolved.AllowsConsumerTool("tools-service__search"), nil
	}); err != nil {
		t.Fatalf("ResolveMCP(after native ADS scope change) did not apply the new tool list: %v", err)
	}

	updatePublishedResource(t, ctx, apiClient, mcpRoute, func() {
		mcpRoute.Spec.Authentication.Grants = nil
	})

	if err := wait.PollUntilContextTimeout(ctx, time.Millisecond, 5*time.Second, true, func(context.Context) (bool, error) {
		view, _ := loader.Snapshot()
		_, err := view.ResolveMCP(entry, "/mcp", authorization, time.Now())

		return errors.Is(err, aiproxyxds.ErrConsumerForbidden), nil
	}); err != nil {
		t.Fatalf("ResolveMCP(after native ADS grant removal) did not return ErrConsumerForbidden: %v", err)
	}

	if err := apiClient.Delete(ctx, modelRoute); err != nil {
		t.Fatalf("delete ModelRoute: %v", err)
	}

	if err := apiClient.Delete(ctx, mcpRoute); err != nil {
		t.Fatalf("delete MCPRoute: %v", err)
	}

	if err := wait.PollUntilContextTimeout(ctx, time.Millisecond, 5*time.Second, true, func(context.Context) (bool, error) {
		view, loaded := loader.Snapshot()
		_, modelErr := view.ResolveModel(entry, "coding", aiproxyxds.ConsumerCredentials{}, time.Now())
		_, mcpErr := view.ResolveMCP(entry, "/mcp", nil, time.Now())

		return loaded && errors.Is(modelErr, aiproxyxds.ErrModelRouteNotFound) && errors.Is(mcpErr, aiproxyxds.ErrMCPRouteNotFound), nil
	}); err != nil {
		t.Fatalf("Capture(valid empty native ADS configuration) error = %v", err)
	}
}

// newPublicationADSClient 从公开 ADS 边界读取真实 Publisher，不暴露生产缓存给测试。
func newPublicationADSClient(t *testing.T, publisher *xds.Publisher) *grpc.ClientConn {
	t.Helper()

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("Listen(temporary ADS address) error = %v", err)
	}

	address := listener.Addr().String()
	if err := listener.Close(); err != nil {
		t.Fatalf("Close(temporary ADS address) error = %v", err)
	}

	ctx, cancel := context.WithCancel(t.Context())
	server := xds.NewServer(address, publisher, logr.Discard())
	finished := make(chan error, 1)
	go func() { finished <- server.Start(ctx) }()
	t.Cleanup(func() {
		cancel()
		select {
		case err := <-finished:
			if err != nil {
				t.Errorf("Start(ADS) error = %v", err)
			}
		case <-time.After(3 * time.Second):
			t.Error("Start(ADS) did not stop within 3s")
		}
	})

	connection, err := grpc.NewClient(address, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatalf("NewClient(ADS) error = %v", err)
	}

	t.Cleanup(func() {
		if err := connection.Close(); err != nil {
			t.Errorf("Close(ADS client) error = %v", err)
		}
	})

	return connection
}

func (m *publicationManager) GetCache() cache.Cache {
	return m.cache
}

func (m *publicationManager) GetControllerOptions() ctrlconfig.Controller {
	return ctrlconfig.Controller{SkipNameValidation: new(true)}
}

func (m *publicationManager) GetLogger() logr.Logger {
	return logr.Discard()
}

func (m *publicationManager) Add(runnable manager.Runnable) error {
	m.runnable = runnable

	return nil
}

func (c *publicationCache) GetInformer(_ context.Context, object client.Object, _ ...cache.InformerGetOption) (cache.Informer, error) {
	informer := c.informers[reflect.TypeOf(object)]
	if informer == nil {
		return nil, fmt.Errorf("test informer for %T is not registered", object)
	}

	return informer, nil
}

func (c *publicationCache) WaitForCacheSync(ctx context.Context) bool {
	synced := make([]toolscache.InformerSynced, 0, len(c.informers))
	for _, informer := range c.informers {
		synced = append(synced, informer.HasSynced)
	}

	return toolscache.WaitForCacheSync(ctx.Done(), synced...)
}

func (c *publicationCache) IsWatchListSemanticsUnSupported() bool {
	return true
}

func startPublicationController(t *testing.T, apiClient client.WithWatch, publisher *xds.Publisher) {
	t.Helper()

	resourceCache := &publicationCache{informers: make(map[reflect.Type]toolscache.SharedIndexInformer)}
	for _, resource := range []struct {
		object client.Object
		list   client.ObjectList
	}{
		{&gatewayv1alpha1.Gateway{}, &gatewayv1alpha1.GatewayList{}},
		{&gatewayv1alpha1.HTTPRoute{}, &gatewayv1alpha1.HTTPRouteList{}},
		{&gatewayv1alpha1.Backend{}, &gatewayv1alpha1.BackendList{}},
		{&gatewayv1alpha1.AIBackend{}, &gatewayv1alpha1.AIBackendList{}},
		{&gatewayv1alpha1.ModelRoute{}, &gatewayv1alpha1.ModelRouteList{}},
		{&gatewayv1alpha1.MCPRoute{}, &gatewayv1alpha1.MCPRouteList{}},
		{&gatewayv1alpha1.MCPBackend{}, &gatewayv1alpha1.MCPBackendList{}},
		{&corev1.Secret{}, &corev1.SecretList{}},
		{&gatewayv1alpha1.Consumer{}, &gatewayv1alpha1.ConsumerList{}},
		{&gatewayv1alpha1.ConsumerKey{}, &gatewayv1alpha1.ConsumerKeyList{}},
	} {
		lw := &toolscache.ListWatch{
			ListWithContextFunc: func(ctx context.Context, options metav1.ListOptions) (runtime.Object, error) {
				result := resource.list.DeepCopyObject().(client.ObjectList)
				err := apiClient.List(ctx, result, &client.ListOptions{Raw: &options})

				return result, err
			},
			WatchFuncWithContext: func(ctx context.Context, options metav1.ListOptions) (watch.Interface, error) {
				return apiClient.Watch(ctx, resource.list.DeepCopyObject().(client.ObjectList), &client.ListOptions{Raw: &options})
			},
		}
		// Fake Client 只提供常规 List/Watch，没有流式初始事件和 bookmark。
		source := toolscache.ToListWatcherWithWatchListSemantics(lw, resourceCache)
		informer := toolscache.NewSharedIndexInformer(source, resource.object, 0, nil)
		resourceCache.informers[reflect.TypeOf(resource.object)] = informer
		go informer.RunWithContext(t.Context())
	}

	mgr := &publicationManager{cache: resourceCache}
	if err := gatewaycontroller.New(apiClient, publisher).SetupWithManager(mgr); err != nil {
		t.Fatalf("setup Gateway controller: %v", err)
	}

	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- mgr.runnable.Start(ctx) }()
	t.Cleanup(func() {
		cancel()
		if err := <-done; err != nil && !errors.Is(err, context.Canceled) {
			t.Errorf("start Gateway controller: %v", err)
		}
	})
}

func newPublicationClient(t *testing.T, objects ...client.Object) client.WithWatch {
	t.Helper()

	scheme := runtime.NewScheme()
	if err := corev1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}

	if err := gatewayv1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}

	return fake.NewClientBuilder().WithScheme(scheme).WithObjects(objects...).
		WithStatusSubresource(&gatewayv1alpha1.Gateway{}, &gatewayv1alpha1.AIBackend{},
			&gatewayv1alpha1.MCPBackend{}, &gatewayv1alpha1.MCPRoute{}).Build()
}

func updatePublishedResource(t *testing.T, ctx context.Context, apiClient client.Client, object client.Object, change func()) {
	t.Helper()

	key := client.ObjectKeyFromObject(object)
	if err := wait.PollUntilContextCancel(ctx, time.Millisecond, true, func(ctx context.Context) (bool, error) {
		if err := apiClient.Get(ctx, key, object); err != nil {
			return false, err
		}

		change()
		object.SetGeneration(object.GetGeneration() + 1)
		if err := apiClient.Update(ctx, object); err != nil {
			if apierrors.IsConflict(err) {
				return false, nil
			}

			return false, err
		}

		return true, nil
	}); err != nil {
		t.Fatalf("update %T %s: %v", object, key, err)
	}
}

func aiPublicationObjects() (*gatewayv1alpha1.ModelRoute, *gatewayv1alpha1.MCPRoute, *gatewayv1alpha1.MCPBackend, []client.Object) {
	edge := &gatewayv1alpha1.Gateway{
		ObjectMeta: metav1.ObjectMeta{Namespace: "team-a", Name: "public", CreationTimestamp: metav1.Unix(1, 0)},
		Spec: gatewayv1alpha1.GatewaySpec{Listeners: []gatewayv1alpha1.Listener{
			{Name: "api", Port: 8080, Protocol: gatewayv1alpha1.ProtocolHTTP, Hostname: "gateway.example.com"},
		}},
	}
	modelNetwork := &gatewayv1alpha1.Backend{
		ObjectMeta: metav1.ObjectMeta{Namespace: "team-a", Name: "model-network"},
		Spec: gatewayv1alpha1.BackendSpec{Endpoints: []gatewayv1alpha1.Endpoint{
			{Address: "model.internal.example", Port: 8081, Weight: 1},
		}},
	}
	toolsNetwork := &gatewayv1alpha1.Backend{
		ObjectMeta: metav1.ObjectMeta{Namespace: "team-a", Name: "tools-network"},
		Spec: gatewayv1alpha1.BackendSpec{Endpoints: []gatewayv1alpha1.Endpoint{
			{Address: "tools.internal.example", Port: 8082, Weight: 1},
		}},
	}
	modelBackend := &gatewayv1alpha1.AIBackend{
		ObjectMeta: metav1.ObjectMeta{Namespace: "team-a", Name: "model-service"},
		Spec: gatewayv1alpha1.AIBackendSpec{
			BackendRef: gatewayv1alpha1.BackendReference{Name: "model-network"},
			Schema:     gatewayv1alpha1.APISchema{Name: gatewayv1alpha1.APISchemaOpenAI, Prefix: "/v1"},
		},
	}
	toolsBackend := &gatewayv1alpha1.MCPBackend{
		ObjectMeta: metav1.ObjectMeta{Namespace: "team-a", Name: "tools-service"},
		Spec: gatewayv1alpha1.MCPBackendSpec{
			BackendRef: gatewayv1alpha1.BackendReference{Name: "tools-network"},
			Path:       new("/stream"),
		},
	}
	modelRoute := &gatewayv1alpha1.ModelRoute{
		ObjectMeta: metav1.ObjectMeta{Namespace: "team-a", Name: "coding", CreationTimestamp: metav1.Unix(2, 0)},
		Spec: gatewayv1alpha1.ModelRouteSpec{
			ParentRefs: []gatewayv1alpha1.ParentReference{{Name: "public", SectionName: "api"}},
			Rules: []gatewayv1alpha1.ModelRouteRule{{
				Matches: []gatewayv1alpha1.ModelRouteMatch{{Headers: []gatewayv1alpha1.HTTPHeaderMatch{
					{Name: "x-ai-eg-model", Type: gatewayv1alpha1.HeaderMatchExact, Value: "coding"},
				}}},
				BackendRefs: []gatewayv1alpha1.AIBackendReference{{Name: "model-service", ModelNameOverride: "code-v2"}},
			}},
		},
	}
	mcpRoute := &gatewayv1alpha1.MCPRoute{
		ObjectMeta: metav1.ObjectMeta{Namespace: "team-a", Name: "tools"},
		Spec: gatewayv1alpha1.MCPRouteSpec{
			ParentRefs:  []gatewayv1alpha1.ParentReference{{Name: "public", SectionName: "api"}},
			Path:        new("/mcp"),
			BackendRefs: []gatewayv1alpha1.MCPBackendReference{{Name: "tools-service", ToolPrefix: "tools-service"}},
		},
	}

	return modelRoute, mcpRoute, toolsBackend, []client.Object{edge, modelNetwork, toolsNetwork, modelBackend, toolsBackend, modelRoute, mcpRoute}
}
