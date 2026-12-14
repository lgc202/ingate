package gateway

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/google/go-cmp/cmp"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/util/workqueue"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	"github.com/lgc202/ingate/internal/controllermanager/dataplane"
	"github.com/lgc202/ingate/internal/pkg/aidataplane"
	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
)

type publisherFunc func(context.Context, dataplane.Config) error

func TestReconcilePublishesAcceptedResources(t *testing.T) {
	first := gatewayResource("first", 1, listener("http", 8080, ""))
	conflicting := gatewayResource("conflicting", 2, listener("http", 8080, ""))
	valid := routeResource("valid", 1, "first", "http", "backend", gatewayv1alpha1.PathMatchPrefix)
	rejected := routeResource("rejected", 2, "conflicting", "http", "backend", gatewayv1alpha1.PathMatchPrefix)
	backend := backendResource("backend")
	apiClient := newFakeClient(t, &conflicting, &first, &rejected, &valid, &backend)

	var published dataplane.Config
	var calls int
	r := newTestReconciler(t, apiClient, publisherFunc(func(_ context.Context, config dataplane.Config) error {
		published = config
		calls++

		return nil
	}))
	if _, err := r.Reconcile(t.Context(), sharedRequest()); err != nil {
		t.Fatalf("Reconcile(shared request) error = %v", err)
	}

	want := dataplane.Config{
		Listeners: []dataplane.Listener{{
			Port: 8080,
			Hosts: []dataplane.Host{{
				Name: "gateway/first/listener/http",
				Routes: []dataplane.Route{{
					Name: "valid/rule/0/match/0", PathType: dataplane.PathMatchPrefix,
					Path: "/api", BackendName: "backend",
				}},
			}},
		}},
		Backends: []dataplane.Backend{{
			Name: "backend",
			Endpoints: []dataplane.Endpoint{{
				Address: "127.0.0.1", Port: 8081, Weight: 1,
			}},
		}},
	}

	if diff := cmp.Diff(want, published); diff != "" {
		t.Errorf("Reconcile(shared request) published configuration mismatch (-want +got):\n%s", diff)
	}

	if calls != 1 {
		t.Errorf("Reconcile(shared request) publish calls = %d, want 1", calls)
	}
}

func TestReconcilePublishesEmptyConfiguration(t *testing.T) {
	apiClient := newFakeClient(t)
	var published dataplane.Config
	var calls int
	r := newTestReconciler(t, apiClient, publisherFunc(func(_ context.Context, config dataplane.Config) error {
		published = config
		calls++

		return nil
	}))
	if _, err := r.Reconcile(t.Context(), sharedRequest()); err != nil {
		t.Fatalf("Reconcile(empty resources) error = %v", err)
	}

	if calls != 1 {
		t.Errorf("Reconcile(empty resources) publish calls = %d, want 1", calls)
	}

	if diff := cmp.Diff(dataplane.Config{}, published); diff != "" {
		t.Errorf("Reconcile(empty resources) published configuration mismatch (-want +got):\n%s", diff)
	}
}

func TestReconcileDoesNotListRawResources(t *testing.T) {
	snapshot := aiResourceSnapshot()
	apiClient := aiResourceClient(t, snapshot)
	reads := interceptor.NewClient(apiClient, interceptor.Funcs{
		List: func(context.Context, client.WithWatch, client.ObjectList, ...client.ListOption) error {
			t.Error("Reconcile listed raw resources instead of reading compiled collections")

			return errors.New("raw List is forbidden")
		},
	})
	var publishes int
	r := New(reads, publisherFunc(func(context.Context, dataplane.Config) error {
		publishes++

		return nil
	}))
	setTestResources(t, r, snapshot)

	if _, err := r.Reconcile(t.Context(), sharedRequest()); err != nil {
		t.Fatalf("Reconcile(compiled collections) error = %v, want nil", err)
	}

	if publishes != 1 {
		t.Errorf("Reconcile(compiled collections) HTTP publishes = %d, want 1", publishes)
	}
}

func TestReconcileReturnsPublishFailure(t *testing.T) {
	wantErr := errors.New("publisher unavailable")
	r := newTestReconciler(t, newFakeClient(t), publisherFunc(func(context.Context, dataplane.Config) error {
		return wantErr
	}))

	_, err := r.Reconcile(t.Context(), sharedRequest())
	if !errors.Is(err, wantErr) {
		t.Errorf("Reconcile(publish failure) error = %v, want wrapped %v", err, wantErr)
	}
}

func TestSharedRequestSources(t *testing.T) {
	queue := workqueue.NewTypedRateLimitingQueue(workqueue.DefaultTypedControllerRateLimiter[reconcile.Request]())
	t.Cleanup(queue.ShutDown)
	if err := enqueueInitialReconcile(t.Context(), queue); err != nil {
		t.Fatalf("enqueueInitialReconcile() error = %v", err)
	}

	if queue.Len() != 2 {
		t.Fatalf("enqueueInitialReconcile() queue length = %d, want 2", queue.Len())
	}

	request, shutdown := queue.Get()
	if shutdown {
		t.Fatal("enqueueInitialReconcile() shut down the request queue")
	}

	queue.Done(request)
	if request != sharedRequest() {
		t.Errorf("enqueueInitialReconcile() request = %v, want %v", request, sharedRequest())
	}

	request, _ = queue.Get()
	queue.Done(request)
	if request.Name != consumerRequestName {
		t.Errorf("enqueueInitialReconcile() second request = %v, want %s", request, consumerRequestName)
	}
}

func TestReconcileWritesAcceptedStatuses(t *testing.T) {
	first := gatewayResource("first", 1, listener("http", 8080, ""))
	conflicting := gatewayResource("conflicting", 2, listener("http", 8080, ""))
	valid := routeResource("valid", 1, "first", "http", "backend", gatewayv1alpha1.PathMatchPrefix)
	rejected := routeResource("rejected", 2, "conflicting", "http", "backend", gatewayv1alpha1.PathMatchPrefix)
	first.Generation = 3
	conflicting.Generation = 4
	valid.Generation = 5
	rejected.Generation = 6
	backend := backendResource("backend")
	apiClient := newFakeClient(t, &first, &conflicting, &valid, &rejected, &backend)
	r := newTestReconciler(t, apiClient, publisherFunc(func(context.Context, dataplane.Config) error { return nil }))

	if _, err := r.Reconcile(t.Context(), sharedRequest()); err != nil {
		t.Fatalf("Reconcile() error = %v", err)
	}

	assertGatewayCondition(t, apiClient, "first", metav1.ConditionTrue, "Accepted", 3)
	assertGatewayCondition(t, apiClient, "conflicting", metav1.ConditionFalse, "ListenerConflict", 4)
	assertHTTPRouteCondition(t, apiClient, "valid", metav1.ConditionTrue, "Accepted", 5)
	assertHTTPRouteCondition(t, apiClient, "rejected", metav1.ConditionFalse, "NoMatchingParent", 6)

	var stored gatewayv1alpha1.Backend
	if err := apiClient.Get(t.Context(), types.NamespacedName{Name: "backend"}, &stored); err != nil {
		t.Fatalf("Get(Backend) error = %v", err)
	}

	if len(stored.Status.Conditions) != 0 {
		t.Errorf("Backend conditions = %v, want none", stored.Status.Conditions)
	}
}

func TestReconcileDoesNotWriteStatusAfterPublishFailure(t *testing.T) {
	gateway := gatewayResource("gateway", 1, listener("http", 8080, ""))
	apiClient := newFakeClient(t, &gateway)
	wantErr := errors.New("publisher unavailable")
	r := newTestReconciler(t, apiClient, publisherFunc(func(context.Context, dataplane.Config) error { return wantErr }))

	if _, err := r.Reconcile(t.Context(), sharedRequest()); !errors.Is(err, wantErr) {
		t.Fatalf("Reconcile() error = %v, want wrapped %v", err, wantErr)
	}

	var stored gatewayv1alpha1.Gateway
	if err := apiClient.Get(t.Context(), types.NamespacedName{Name: gateway.Name}, &stored); err != nil {
		t.Fatalf("Get(Gateway) error = %v", err)
	}

	if len(stored.Status.Conditions) != 0 {
		t.Errorf("Gateway conditions = %v, want none", stored.Status.Conditions)
	}
}

func TestReconcileReturnsStatusUpdateFailure(t *testing.T) {
	gateway := gatewayResource("gateway", 1, listener("http", 8080, ""))
	wantErr := errors.New("status unavailable")
	apiClient := fake.NewClientBuilder().
		WithScheme(newTestScheme(t)).
		WithObjects(&gateway, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "control-plane"}}).
		WithStatusSubresource(&gatewayv1alpha1.Gateway{}).
		WithInterceptorFuncs(interceptor.Funcs{
			SubResourceUpdate: func(context.Context, client.Client, string, client.Object, ...client.SubResourceUpdateOption) error {
				return wantErr
			},
		}).
		Build()
	var published bool
	r := newTestReconciler(t, apiClient, publisherFunc(func(context.Context, dataplane.Config) error {
		published = true
		return nil
	}))

	if _, err := r.Reconcile(t.Context(), sharedRequest()); !errors.Is(err, wantErr) {
		t.Errorf("Reconcile() error = %v, want wrapped %v", err, wantErr)
	}

	if !published {
		t.Error("Reconcile() did not publish before updating Status")
	}
}

func (f publisherFunc) PublishTopology(
	ctx context.Context,
	http dataplane.Config,
	_ *aidataplane.Config,
	_ map[string]dataplane.AIResource,
) (error, error) {
	return f(ctx, http), nil
}

func (f publisherFunc) PublishBackend(context.Context, dataplane.Backend) error {
	return nil
}

func (f publisherFunc) PublishConsumerKeys(context.Context, map[string]dataplane.AIResource) error {
	return nil
}

func (f publisherFunc) SupportsHTTPS() bool {
	return true
}

func newTestReconciler(
	t *testing.T,
	apiClient client.Client,
	publisher Publisher,
) *Reconciler {
	t.Helper()

	r := New(apiClient, publisher)
	loadTestCollections(t, r)

	return r
}

// loadTestCollections 将当前 API 场景装入只读集合，供不启动 Informer 的协调测试使用。
func loadTestCollections(t *testing.T, reconciler *Reconciler) {
	t.Helper()
	fixtures := readTestResources(t, reconciler.client)
	setTestResources(t, reconciler, fixtures)
}

func readTestResources(t *testing.T, apiClient client.Reader) resourceFixtures {
	t.Helper()
	var fixtures resourceFixtures
	for _, list := range []client.ObjectList{
		&fixtures.gateways, &fixtures.httpRoutes, &fixtures.backends,
		&fixtures.aiBackends, &fixtures.modelRoutes, &fixtures.mcpRoutes,
		&fixtures.mcpBackends, &fixtures.secrets,
	} {
		if err := apiClient.List(t.Context(), list); err != nil {
			t.Fatalf("List(%T) for test collections error = %v, want nil", list, err)
		}
	}

	return fixtures
}

func newFakeClient(t *testing.T, objects ...client.Object) client.WithWatch {
	t.Helper()

	objects = append(objects, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "control-plane"}})

	return fake.NewClientBuilder().
		WithScheme(newTestScheme(t)).
		WithObjects(objects...).
		WithStatusSubresource(&gatewayv1alpha1.Gateway{}, &gatewayv1alpha1.HTTPRoute{}, &gatewayv1alpha1.AIBackend{}, &gatewayv1alpha1.MCPBackend{}, &gatewayv1alpha1.MCPRoute{}).
		Build()
}

func newTestScheme(t *testing.T) *runtime.Scheme {
	t.Helper()

	scheme := runtime.NewScheme()
	if err := corev1.AddToScheme(scheme); err != nil {
		t.Fatalf("core AddToScheme() error = %v", err)
	}

	if err := gatewayv1alpha1.AddToScheme(scheme); err != nil {
		t.Fatalf("AddToScheme() error = %v", err)
	}

	return scheme
}

func assertAcceptedCondition(
	t *testing.T,
	conditions []metav1.Condition,
	status metav1.ConditionStatus,
	reason string,
	generation int64,
) {
	t.Helper()
	condition := meta.FindStatusCondition(conditions, gatewayv1alpha1.ConditionAccepted)
	if condition == nil {
		t.Fatal("Accepted condition not found")
	}

	if condition.Status != status || condition.Reason != reason || condition.ObservedGeneration != generation {
		t.Errorf("Accepted condition = %+v, want status %q, reason %q, generation %d", condition, status, reason, generation)
	}
}

type aiPublisherStub struct {
	publisherFunc
	publishAI func(context.Context, aidataplane.Config) error
}

func TestReconcilePublishesTypedAIConfiguration(t *testing.T) {
	snapshot := aiResourceSnapshot()
	apiClient := aiResourceClient(t, snapshot)
	var published aidataplane.Config
	var calls int
	publisher := aiPublisherStub{
		publisherFunc: func(context.Context, dataplane.Config) error { return nil },
		publishAI: func(ctx context.Context, config aidataplane.Config) error {
			if ctx != t.Context() {
				t.Error("PublishAI() did not receive Reconcile context")
			}

			calls++
			published = config

			return nil
		},
	}
	r := newTestReconciler(t, apiClient, publisher)
	want, err := compileAI(snapshot.compiled())
	if err != nil {
		t.Fatalf("compileAI(expected configuration) error = %v", err)
	}

	_, err = r.Reconcile(t.Context(), sharedRequest())

	if err != nil || calls != 1 {
		t.Fatalf("Reconcile(typed AI) error/calls = %v/%d, want nil/1", err, calls)
	}

	if diff := cmp.Diff(want, published); diff != "" {
		t.Errorf("PublishAI() config mismatch (-want +got):\n%s", diff)
	}
}

func (p aiPublisherStub) PublishTopology(
	ctx context.Context,
	http dataplane.Config,
	ai *aidataplane.Config,
	_ map[string]dataplane.AIResource,
) (error, error) {
	httpErr := p.publisherFunc(ctx, http)
	if ai == nil {
		return httpErr, nil
	}

	return httpErr, p.publishAI(ctx, *ai)
}

func TestReconcileAIStillPublishesAfterHTTPFailure(t *testing.T) {
	for _, statusFailure := range []bool{false, true} {
		fixtures := aiResourceSnapshot()
		apiClient := aiResourceClient(t, fixtures)
		cause := errors.New("HTTP output unavailable")
		var calls int
		publisher := aiPublisherStub{
			publisherFunc: func(context.Context, dataplane.Config) error {
				if !statusFailure {
					return cause
				}

				return nil
			},
			publishAI: func(context.Context, aidataplane.Config) error { calls++; return nil },
		}
		writes := interceptor.NewClient(apiClient, interceptor.Funcs{
			SubResourceUpdate: func(ctx context.Context, underlying client.Client, resource string, object client.Object, options ...client.SubResourceUpdateOption) error {
				if statusFailure {
					return cause
				}

				return underlying.SubResource(resource).Update(ctx, object, options...)
			},
		})
		reconciler := New(writes, publisher)
		loadTestCollections(t, reconciler)

		_, err := reconciler.Reconcile(t.Context(), sharedRequest())

		if !errors.Is(err, cause) || calls != 1 {
			t.Errorf("Reconcile(HTTP status failure %t) error/AI calls = %v/%d, want original error and one AI publish", statusFailure, err, calls)
		}
	}
}

func TestReconcileReturnsBothPublicationErrors(t *testing.T) {
	httpErr, aiErr := errors.New("HTTP unavailable"), errors.New("AI unavailable")
	publisher := aiPublisherStub{
		publisherFunc: func(context.Context, dataplane.Config) error { return httpErr },
		publishAI:     func(context.Context, aidataplane.Config) error { return aiErr },
	}
	reconciler := newTestReconciler(t, newFakeClient(t), publisher)

	_, err := reconciler.Reconcile(t.Context(), sharedRequest())

	if !errors.Is(err, httpErr) || !errors.Is(err, aiErr) {
		t.Errorf("Reconcile(two failures) error = %v, want both publication errors", err)
	}
}

func TestReconcileRejectsInvalidAICompilationBeforePublish(t *testing.T) {
	fixtures := aiResourceSnapshot()
	fixtures.aiBackends.Items[0].Spec.Schema.Prefix = "/%zz"
	apiClient := aiResourceClient(t, fixtures)
	var calls int
	publisher := aiPublisherStub{
		publisherFunc: func(context.Context, dataplane.Config) error { return nil },
		publishAI:     func(context.Context, aidataplane.Config) error { calls++; return nil },
	}
	reconciler := newTestReconciler(t, apiClient, publisher)

	_, err := reconciler.Reconcile(t.Context(), sharedRequest())

	if err == nil || calls != 0 {
		t.Errorf("Reconcile(invalid AI compilation) error/calls = %v/%d, want failure without publishing", err, calls)
	}
}

func TestReconcileIsolatesConflictingMCPRoute(t *testing.T) {
	fixtures := aiResourceSnapshot()
	fixtures.mcpRoutes.Items[0].Generation = 4
	fixtures.mcpRoutes.Items[0].Spec.Path = new(aidataplane.ModelResponsesPath)
	apiClient := aiResourceClient(t, fixtures)
	var published aidataplane.Config
	var calls int
	publisher := aiPublisherStub{
		publisherFunc: func(context.Context, dataplane.Config) error { return nil },
		publishAI: func(_ context.Context, config aidataplane.Config) error {
			calls++
			published = config

			return nil
		},
	}
	reconciler := newTestReconciler(t, apiClient, publisher)

	if _, err := reconciler.Reconcile(t.Context(), sharedRequest()); err != nil {
		t.Fatalf("Reconcile(conflicting MCPRoute) error = %v, want isolated rejection", err)
	}

	if calls != 1 || len(published.Listeners) != 1 || len(published.Listeners[0].Hosts[0].ModelRoutes) != 1 ||
		len(published.Listeners[0].Hosts[0].MCPRoutes) != 0 {
		t.Fatalf("published AI config = %+v (calls=%d), want ModelRoute published and conflicting MCPRoute excluded", published, calls)
	}

	var stored gatewayv1alpha1.MCPRoute
	if err := apiClient.Get(t.Context(), client.ObjectKey{Namespace: "team-a", Name: "tools"}, &stored); err != nil {
		t.Fatalf("Get(MCPRoute) error = %v", err)
	}

	if len(stored.Status.Parents) != 1 {
		t.Fatalf("MCPRoute parent statuses = %+v, want 1", stored.Status.Parents)
	}

	assertAcceptedCondition(t, stored.Status.Parents[0].Conditions, metav1.ConditionFalse, "PathConflict", 4)

	fixtures.mcpRoutes.Items[0].Generation = 5
	fixtures.mcpRoutes.Items[0].Spec.Path = new("/mcp")
	stored.Generation = 5
	stored.Spec.Path = new("/mcp")
	if err := apiClient.Update(t.Context(), &stored); err != nil {
		t.Fatalf("Update(MCPRoute) error = %v", err)
	}

	setTestResources(t, reconciler, fixtures)
	if _, err := reconciler.Reconcile(t.Context(), sharedRequest()); err != nil {
		t.Fatalf("Reconcile(resolved MCPRoute) error = %v", err)
	}

	if len(published.Listeners[0].Hosts[0].MCPRoutes) != 1 {
		t.Fatalf("resolved AI config MCPRoutes = %+v, want 1", published.Listeners[0].Hosts[0].MCPRoutes)
	}

	if err := apiClient.Get(t.Context(), client.ObjectKey{Namespace: "team-a", Name: "tools"}, &stored); err != nil {
		t.Fatalf("Get(resolved MCPRoute) error = %v", err)
	}

	if condition := meta.FindStatusCondition(stored.Status.Parents[0].Conditions, gatewayv1alpha1.ConditionAccepted); condition != nil {
		t.Errorf("resolved MCPRoute Accepted condition = %+v, want cleared after conflict resolves", condition)
	}
}

func aiResourceClient(t *testing.T, snapshot resourceFixtures, additional ...client.Object) client.WithWatch {
	t.Helper()

	var objects []client.Object
	for i := range snapshot.gateways.Items {
		objects = append(objects, &snapshot.gateways.Items[i])
	}

	for i := range snapshot.backends.Items {
		objects = append(objects, &snapshot.backends.Items[i])
	}

	for i := range snapshot.httpRoutes.Items {
		objects = append(objects, &snapshot.httpRoutes.Items[i])
	}

	for i := range snapshot.aiBackends.Items {
		objects = append(objects, &snapshot.aiBackends.Items[i])
	}

	for i := range snapshot.modelRoutes.Items {
		objects = append(objects, &snapshot.modelRoutes.Items[i])
	}

	for i := range snapshot.mcpBackends.Items {
		objects = append(objects, &snapshot.mcpBackends.Items[i])
	}

	for i := range snapshot.mcpRoutes.Items {
		objects = append(objects, &snapshot.mcpRoutes.Items[i])
	}

	objects = append(objects, additional...)

	return newFakeClient(t, objects...)
}

func TestStatusUpdatesConfirmOnlyCompiledGeneration(t *testing.T) {
	tests := []struct {
		name       string
		change     func(context.Context, client.Client, client.Object) error
		wantWrites int
	}{
		{name: "same instance and generation", wantWrites: 2},
		{
			name: "newer generation",
			change: func(ctx context.Context, apiClient client.Client, object client.Object) error {
				object.SetGeneration(object.GetGeneration() + 1)

				return apiClient.Update(ctx, object)
			},
		},
		{
			name: "replacement instance",
			change: func(ctx context.Context, apiClient client.Client, object client.Object) error {
				if err := apiClient.Delete(ctx, object); err != nil {
					return err
				}

				object.SetUID(types.UID("replacement-" + object.GetName()))
				object.SetResourceVersion("")

				return apiClient.Create(ctx, object)
			},
		},
		{
			name: "already deleted",
			change: func(ctx context.Context, apiClient client.Client, object client.Object) error {
				return apiClient.Delete(ctx, object)
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gateway := gatewayResource("edge", 1, listener("http", 8080, ""))
			route := routeResource("orders", 1, "edge", "http", "orders", gatewayv1alpha1.PathMatchPrefix)
			gateway.UID, route.UID = "old-gateway", "old-route"
			gateway.Generation, route.Generation = 1, 1
			compiledGateway := *projectGateway(&gateway)
			compiledRoute := compileHTTPRoute(&route)
			apiClient := newFakeClient(t, &gateway, &route)
			for _, object := range []client.Object{&gateway, &route} {
				if err := apiClient.Get(t.Context(), client.ObjectKeyFromObject(object), object); err != nil {
					t.Fatalf("Get(%T) error = %v, want nil", object, err)
				}

				if tt.change != nil {
					if err := tt.change(t.Context(), apiClient, object); err != nil {
						t.Fatalf("prepare %s(%T) error = %v, want nil", tt.name, object, err)
					}
				}
			}

			var writes int
			statusClient := interceptor.NewClient(apiClient, interceptor.Funcs{
				SubResourceUpdate: func(
					ctx context.Context,
					underlying client.Client,
					name string,
					object client.Object,
					options ...client.SubResourceUpdateOption,
				) error {
					writes++

					return underlying.SubResource(name).Update(ctx, object, options...)
				},
			})
			r := New(statusClient, nil)
			statuses := []*httpRouteStatus{{
				route: compiledRoute,
				parents: []httpRouteParentResolution{{
					parentRef: route.Spec.ParentRefs[0],
					accepted:  true,
					reason:    "Accepted",
					message:   "attached",
				}},
			}}

			if err := r.updateGatewayStatuses(t.Context(), []gatewayv1alpha1.Gateway{compiledGateway}, nil, nil, true); err != nil {
				t.Fatalf("updateGatewayStatuses(%s) error = %v, want nil", tt.name, err)
			}

			if err := r.updateHTTPRouteStatuses(t.Context(), statuses); err != nil {
				t.Fatalf("updateHTTPRouteStatuses(%s) error = %v, want nil", tt.name, err)
			}

			if writes != tt.wantWrites {
				t.Errorf("status writes(%s) = %d, want %d", tt.name, writes, tt.wantWrites)
			}
		})
	}
}

func TestGatewayStatusReportsHTTPSBlockedWithoutSecureADS(t *testing.T) {
	secure := listener("https", 443, "example.com")
	secure.Protocol = gatewayv1alpha1.ProtocolHTTPS
	gateway := gatewayResource("edge", 1, listener("http", 8080, ""), secure)
	entry := listenerEntry{origin: gateway.ObjectMeta, listener: secure}
	certificates := map[string]*dataplane.ListenerTLSSettings{
		entry.ResourceName(): {Name: "tls/team-a/edge"},
	}
	reconciler := New(newFakeClient(t, &gateway), nil)
	compiled := []gatewayv1alpha1.Gateway{*projectGateway(&gateway)}

	if err := reconciler.updateGatewayStatuses(t.Context(), compiled, nil, certificates, false); err != nil {
		t.Fatal(err)
	}

	if err := reconciler.client.Get(t.Context(), client.ObjectKeyFromObject(&gateway), &gateway); err != nil {
		t.Fatal(err)
	}

	conditions := gateway.Status.Conditions
	if !meta.IsStatusConditionTrue(conditions, gatewayv1alpha1.ConditionAccepted) ||
		!meta.IsStatusConditionTrue(conditions, "ResolvedRefs") {
		t.Fatal("the admitted Gateway and valid certificate reference should remain visible")
	}

	if programmed := meta.FindStatusCondition(conditions, "Programmed"); programmed == nil ||
		programmed.Status != metav1.ConditionFalse || programmed.Reason != "SecureADSRequired" {
		t.Errorf("Programmed = %v, want False with reason SecureADSRequired", programmed)
	}
}

func TestCompileSeparatesNamespacedResources(t *testing.T) {
	snapshot := namespacedHTTPResources()
	before := snapshot
	before.gateways = *snapshot.gateways.DeepCopy()
	before.httpRoutes = *snapshot.httpRoutes.DeepCopy()
	before.backends = *snapshot.backends.DeepCopy()
	compiled := snapshot.compiled()
	got := compile(resolve(compiled.gateways.Items, compiled.httpRoutes, compiled.backends))
	want := dataplane.Config{Listeners: []dataplane.Listener{{Port: 8080}}}
	for _, namespace := range []string{"team-a", "team-b"} {
		want.Listeners[0].Hosts = append(want.Listeners[0].Hosts, dataplane.Host{
			Name:     "gateway/" + namespace + "/edge/listener/http",
			Hostname: namespace + ".example.com",
			Routes: []dataplane.Route{{
				Name:        namespace + "/api/rule/0/match/0",
				PathType:    dataplane.PathMatchPrefix,
				Path:        "/api",
				BackendName: namespace + "/backend",
			}},
		})
		want.Backends = append(want.Backends, dataplane.Backend{
			Name:      namespace + "/backend",
			Endpoints: []dataplane.Endpoint{{Address: namespace + ".backend.example.com", Port: 8081, Weight: 1}},
		})
	}

	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("compile(same names in two namespaces) mismatch (-want +got):\n%s", diff)
	}

	if diff := cmp.Diff(before, snapshot, cmp.AllowUnexported(resourceFixtures{})); diff != "" {
		t.Errorf("compile(namespaced resources) changed snapshot (-want +got):\n%s", diff)
	}

	slices.Reverse(snapshot.gateways.Items)
	slices.Reverse(snapshot.httpRoutes.Items)
	slices.Reverse(snapshot.backends.Items)
	compiled = snapshot.compiled()
	reversed := compile(resolve(compiled.gateways.Items, compiled.httpRoutes, compiled.backends))
	if diff := cmp.Diff(want, reversed); diff != "" {
		t.Errorf("compile(reversed namespaced resources) mismatch (-want +got):\n%s", diff)
	}
}

func TestResolveDoesNotAttachToAnotherNamespace(t *testing.T) {
	snapshot := namespacedHTTPResources()
	compiled := snapshot.compiled()
	result := resolve(compiled.gateways.Items[1:], compiled.httpRoutes[:1], compiled.backends)
	if len(result.bindings) != 0 || len(result.backends) != 0 {
		t.Errorf("resolve(team-a route, team-b Gateway) bindings = %+v, backends = %+v, want none", result.bindings, result.backends)
	}

	if len(result.parents) != 1 {
		t.Fatalf("resolve(team-a route, team-b Gateway) parents = %d, want 1", len(result.parents))
	}

	if got := result.parents[0]; got.accepted || got.reason != "NoMatchingParent" || got.missingBackend != "" {
		t.Errorf("resolve(team-a route, team-b Gateway) parent = %+v, want rejected parent with resolved local Backend", got)
	}
}

func TestResolveDoesNotForwardToAnotherNamespace(t *testing.T) {
	snapshot := namespacedHTTPResources()
	compiled := snapshot.compiled()
	result := resolve(compiled.gateways.Items[:1], compiled.httpRoutes[:1], compiled.backends[1:])
	config := compile(result)
	want := dataplane.Config{Listeners: []dataplane.Listener{{
		Port: 8080,
		Hosts: []dataplane.Host{{
			Name:     "gateway/team-a/edge/listener/http",
			Hostname: "team-a.example.com",
			Routes:   []dataplane.Route{{Name: "team-a/api/rule/0/match/0", PathType: dataplane.PathMatchPrefix, Path: "/api"}},
		}},
	}}}
	if diff := cmp.Diff(want, config); diff != "" {
		t.Errorf("compile(team-a route, only team-b Backend) mismatch (-want +got):\n%s", diff)
	}

	if len(result.parents) != 1 {
		t.Fatalf("resolve(team-a route, only team-b Backend) parents = %d, want 1", len(result.parents))
	}

	if got := result.parents[0]; !got.accepted || got.missingBackend != "backend" {
		t.Errorf("resolve(team-a route, only team-b Backend) parent = %+v, want accepted and missing local backend", got)
	}
}

func TestReconcileSeparatesNamespacedRouteStatuses(t *testing.T) {
	snapshot := namespacedHTTPResources()
	apiClient := newFakeClient(t,
		&snapshot.gateways.Items[0], &snapshot.gateways.Items[1],
		&snapshot.httpRoutes.Items[0], &snapshot.httpRoutes.Items[1], &snapshot.backends.Items[0],
	)
	r := newTestReconciler(t, apiClient, publisherFunc(func(context.Context, dataplane.Config) error { return nil }))
	if _, err := r.Reconcile(t.Context(), sharedRequest()); err != nil {
		t.Fatalf("Reconcile(namespaced resources) error = %v", err)
	}

	var before []gatewayv1alpha1.HTTPRoute
	for _, namespace := range []string{"team-a", "team-b"} {
		key := client.ObjectKey{Namespace: namespace, Name: "api"}
		var route gatewayv1alpha1.HTTPRoute
		if err := apiClient.Get(t.Context(), key, &route); err != nil {
			t.Fatalf("Get(HTTPRoute %s) error = %v", key, err)
		}

		before = append(before, route)
		if len(route.Status.Parents) != 1 {
			t.Fatalf("HTTPRoute %s parents = %d, want 1", key, len(route.Status.Parents))
		}

		assertAcceptedCondition(t, route.Status.Parents[0].Conditions, metav1.ConditionTrue, "Accepted", route.Generation)
		status, reason := metav1.ConditionTrue, "ResolvedRefs"
		if namespace == "team-b" {
			status, reason = metav1.ConditionFalse, "BackendNotFound"
		}

		condition := meta.FindStatusCondition(route.Status.Parents[0].Conditions, "ResolvedRefs")
		if condition == nil || condition.Status != status || condition.Reason != reason {
			t.Errorf("HTTPRoute %s ResolvedRefs = %+v, want %s/%s", key, condition, status, reason)
		}
	}

	if _, err := r.Reconcile(t.Context(), sharedRequest()); err != nil {
		t.Fatalf("Reconcile(unchanged namespaced resources) error = %v", err)
	}

	for _, previous := range before {
		key := client.ObjectKeyFromObject(&previous)
		var current gatewayv1alpha1.HTTPRoute
		if err := apiClient.Get(t.Context(), key, &current); err != nil {
			t.Fatalf("Get(HTTPRoute %s after repeated reconcile) error = %v", key, err)
		}

		if diff := cmp.Diff(previous, current); diff != "" {
			t.Errorf("Reconcile(unchanged HTTPRoute %s) wrote object (-want +got):\n%s", key, diff)
		}
	}
}

func TestReconcileListenerConflictsAcrossNamespaces(t *testing.T) {
	snapshot := namespacedHTTPResources()
	for i := range snapshot.gateways.Items {
		snapshot.gateways.Items[i].Spec.Listeners[0].Hostname = ""
	}

	apiClient := newFakeClient(t, &snapshot.gateways.Items[0], &snapshot.gateways.Items[1])
	r := newTestReconciler(t, apiClient, publisherFunc(func(context.Context, dataplane.Config) error { return nil }))
	if _, err := r.Reconcile(t.Context(), sharedRequest()); err != nil {
		t.Fatalf("Reconcile(conflicting listeners in different namespaces) error = %v", err)
	}

	for _, namespace := range []string{"team-a", "team-b"} {
		key := client.ObjectKey{Namespace: namespace, Name: "edge"}
		var gateway gatewayv1alpha1.Gateway
		if err := apiClient.Get(t.Context(), key, &gateway); err != nil {
			t.Fatalf("Get(Gateway %s) error = %v", key, err)
		}

		status, reason := metav1.ConditionTrue, "Accepted"
		if namespace == "team-b" {
			status, reason = metav1.ConditionFalse, "ListenerConflict"
		}

		assertAcceptedCondition(t, gateway.Status.Conditions, status, reason, gateway.Generation)
	}
}

func namespacedHTTPResources() resourceFixtures {
	var snapshot resourceFixtures
	for _, namespace := range []string{"team-a", "team-b"} {
		gateway := gatewayResource("edge", 1, listener("http", 8080, namespace+".example.com"))
		gateway.Namespace = namespace
		route := routeResource("api", 1, "edge", "http", "backend", gatewayv1alpha1.PathMatchPrefix)
		route.Namespace = namespace
		backend := backendResource("backend")
		backend.Namespace = namespace
		backend.Spec.Endpoints[0].Address = namespace + ".backend.example.com"
		snapshot.gateways.Items = append(snapshot.gateways.Items, gateway)
		snapshot.httpRoutes.Items = append(snapshot.httpRoutes.Items, route)
		snapshot.backends.Items = append(snapshot.backends.Items, backend)
	}

	return snapshot
}
