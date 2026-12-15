package gateway

import (
	"context"
	"crypto/x509"
	"net"
	"reflect"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	corev3 "github.com/envoyproxy/go-control-plane/envoy/config/core/v3"
	routev3 "github.com/envoyproxy/go-control-plane/envoy/config/route/v3"
	discoveryv3 "github.com/envoyproxy/go-control-plane/envoy/service/discovery/v3"
	resourcev3 "github.com/envoyproxy/go-control-plane/pkg/resource/v3"
	"github.com/go-logr/logr"
	"github.com/google/go-cmp/cmp"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/protobuf/testing/protocmp"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/lgc202/ingate/internal/controllermanager/dataplane"
	"github.com/lgc202/ingate/internal/controllermanager/dataplane/xds"
	"github.com/lgc202/ingate/internal/pkg/aidataplane"
	aidataplanev1 "github.com/lgc202/ingate/internal/pkg/rpc/gen/aidataplane/v1"
	gatewayapi "github.com/lgc202/ingate/pkg/apis/gateway"
	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
)

type countedTopologyPublisher struct {
	*xds.Publisher
	httpCalls int
	aiCalls   int
}

func TestGatewayDeletionTransfersPublicAIEntries(t *testing.T) {
	snapshot := aiResourceSnapshot()
	owner := *snapshot.gateways.Items[0].DeepCopy()
	owner.Name = "earlier"
	owner.CreationTimestamp = metav1.Unix(0, 0)
	owner.Finalizers = []string{"example.com/preserve"}
	apiClient := newFakeClient(t, &owner, &snapshot.gateways.Items[0])
	for _, gatewayName := range []string{"earlier", "public"} {
		route := routeResource(gatewayName, 1, gatewayName, "api", "model-network", gatewayv1alpha1.PathMatchPrefix)
		route.Namespace = "team-a"
		snapshot.httpRoutes.Items = append(snapshot.httpRoutes.Items, route)
	}

	publisher := xds.NewPublisher("/run/ingate/ingress.sock", "/run/ingate/egress.sock", nil)
	connection := newPublicationADSClient(t, publisher)
	for _, phase := range []struct {
		name       string
		deleting   bool
		gateway    string
		entryPaths []string
	}{
		{name: "live owner rejects conflicting Gateway", gateway: "earlier"},
		{
			name:     "deleting owner releases public model and MCP entries",
			deleting: true,
			gateway:  "public",
			entryPaths: []string{
				aidataplane.ModelChatCompletionsPath,
				aidataplane.ModelResponsesPath,
				aidataplane.ModelMessagesPath,
				aidataplane.ModelListPath,
				"/mcp",
			},
		},
	} {
		t.Run(phase.name, func(t *testing.T) {
			if phase.deleting {
				if err := apiClient.Delete(t.Context(), &owner); err != nil {
					t.Fatalf("Delete(owner with finalizer) error = %v", err)
				}
			}

			if err := apiClient.List(t.Context(), &snapshot.gateways); err != nil {
				t.Fatalf("List(Gateways) error = %v", err)
			}

			if len(snapshot.gateways.Items) != 2 {
				t.Fatalf("List(Gateways) count = %d, want both retained objects", len(snapshot.gateways.Items))
			}

			for _, gateway := range snapshot.gateways.Items {
				if gateway.Name == owner.Name && gateway.DeletionTimestamp.IsZero() == phase.deleting {
					t.Fatalf("owner deletion timestamp = %v, want deleting %t", gateway.DeletionTimestamp, phase.deleting)
				}
			}

			compiled := snapshot.compiled()
			resolved := resolve(compiled.gateways.Items, compiled.httpRoutes, compiled.backends)
			if !phase.deleting {
				if len(resolved.gatewayConflicts) != 1 || resolved.gatewayConflicts[0].gateway.Name != "public" {
					t.Errorf("resolve(live owner) conflicts = %+v, want public rejected", resolved.gatewayConflicts)
				}
			}

			ai, err := compileAI(compiled)
			if err != nil {
				t.Fatalf("compileAI() error = %v", err)
			}

			reconciler := New(apiClient, publisher)
			setTestResources(t, reconciler, snapshot)
			resources, err := reconciler.sources.readPublication().aiResources()
			if err != nil {
				t.Fatalf("aiResources() error = %v", err)
			}

			httpErr, aiErr := publisher.PublishTopology(t.Context(), compile(resolved), &ai, resources)
			if httpErr != nil || aiErr != nil {
				t.Fatalf("PublishTopology(HTTP/AI) errors = %v / %v", httpErr, aiErr)
			}

			routes := receivePublishedPublicRoutes(t, connection)
			if len(routes.VirtualHosts) != 1 {
				t.Fatalf("published public hosts = %d, want one", len(routes.VirtualHosts))
			}

			host := routes.VirtualHosts[0]
			wantHost := "gateway/team-a/" + phase.gateway + "/listener/api"
			if host.Name != wantHost || !slices.Equal(host.Domains, []string{"gateway.example.com"}) {
				t.Errorf("published public host = %s/%v, want %s/[gateway.example.com]", host.Name, host.Domains, wantHost)
			}

			if len(host.Routes) != len(phase.entryPaths)+1 {
				t.Fatalf("published public routes = %v, want AI paths %v followed by ordinary HTTP", host.Routes, phase.entryPaths)
			}

			for i, entryPath := range phase.entryPaths {
				entry := host.Routes[i]
				if entry.GetMatch().GetPath() != entryPath || entry.GetRoute().GetCluster() != "internal/ai-ingress" {
					t.Errorf("published entry %d = %v, want exact %s to internal/ai-ingress", i, entry, entryPath)
				}
			}

			ordinary := host.Routes[len(phase.entryPaths)]
			wantRoute := "team-a/" + phase.gateway + "/rule/0/match/0"
			if ordinary.Name != wantRoute || ordinary.GetMatch().GetPathSeparatedPrefix() != "/api" || ordinary.GetRoute().GetCluster() != "backend/team-a/model-network" {
				t.Errorf("published ordinary route = %v, want %s /api to same-namespace backend", ordinary, wantRoute)
			}
		})
	}
}

func TestReconcilePublishesAIResourcesOverADS(t *testing.T) {
	fixtures := aiResourceSnapshot()
	fixtures.aiBackends.Items[0].Spec.Schema.Prefix = "v1"
	apiClient := aiResourceClient(t, fixtures)
	publisher := xds.NewPublisher("/run/ingate/ingress.sock", "/run/ingate/egress.sock", nil)
	reconciler := newTestReconciler(t, apiClient, publisher)
	connection := newPublicationADSClient(t, publisher)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()

	if _, err := reconciler.Reconcile(ctx, sharedRequest()); err != nil {
		t.Fatalf("Reconcile(AI Proxy publication) error = %v", err)
	}

	stream, err := discoveryv3.NewAggregatedDiscoveryServiceClient(connection).DeltaAggregatedResources(ctx)
	if err != nil {
		t.Fatalf("DeltaAggregatedResources(AI Proxy publication) error = %v", err)
	}

	if err := stream.Send(&discoveryv3.DeltaDiscoveryRequest{
		Node:    &corev3.Node{Id: "aiproxy-1", Cluster: aidataplane.SharedDataPlaneCluster},
		TypeUrl: aidataplane.ResourceType, ResourceNamesSubscribe: []string{"*"},
	}); err != nil {
		t.Fatalf("Send(AI Proxy publication) error = %v", err)
	}

	response, err := stream.Recv()
	if err != nil {
		t.Fatalf("Recv(AI Proxy publication) error = %v", err)
	}

	if response.TypeUrl != aidataplane.ResourceType || len(response.Resources) != 3 || len(response.RemovedResources) != 0 {
		t.Fatalf("Recv(AI Proxy publication) = %v, want entry, model rule and MCP route", response)
	}

	got := make(map[string]*aidataplanev1.Resource)
	for _, resource := range response.Resources {
		var decoded aidataplanev1.Resource
		if err := resource.Resource.UnmarshalTo(&decoded); err != nil {
			t.Fatalf("UnmarshalTo(AI Proxy %q) error = %v", resource.Name, err)
		}

		got[resource.Name] = &decoded
	}

	if prefix := got["model/team-a/coding/rule/0"].GetModelRule().GetTargets().GetTargets()[0].GetSchema().GetPrefix(); prefix != "/v1" {
		t.Errorf("ADS model schema prefix = %q, want canonical /v1", prefix)
	}

	want := compiledAIResources(t, reconciler.sources.readPublication())
	if diff := cmp.Diff(want, got, protocmp.Transform()); diff != "" {
		t.Errorf("Reconcile → AI Proxy ADS mismatch (-want +got):\n%s", diff)
	}
}

func TestConsumerKeyRotationPublishesOnlyAIKeyDelta(t *testing.T) {
	fixtures := aiResourceSnapshot()
	owner := testConsumerKeyOwner("client-a")[0]
	fixtures.consumers.Items = []gatewayv1alpha1.Consumer{{
		ObjectMeta: metav1.ObjectMeta{Namespace: "team-a", Name: owner.Name, UID: owner.UID},
	}}
	first := gatewayv1alpha1.ConsumerKey{
		ObjectMeta: metav1.ObjectMeta{
			Namespace: "team-a", Name: "key-old", OwnerReferences: []metav1.OwnerReference{owner},
		},
		Spec: gatewayv1alpha1.ConsumerKeySpec{
			ConsumerName: owner.Name, Enabled: true, KeyHash: "sha256:" + strings.Repeat("a", 64),
		},
	}
	fixtures.consumerKeys.Items = []gatewayv1alpha1.ConsumerKey{first}
	publisher := &countedTopologyPublisher{Publisher: xds.NewPublisher("/run/ingate/ingress.sock", "/run/ingate/egress.sock", nil)}
	reconciler := New(aiResourceClient(t, fixtures), publisher)
	setTestResources(t, reconciler, fixtures)

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	request := ctrl.Request{NamespacedName: client.ObjectKey{Name: consumerRequestName}}
	for _, key := range []ctrl.Request{sharedRequest(), request} {
		if _, err := reconciler.Reconcile(ctx, key); err != nil {
			t.Fatalf("publish initial request %v: %v", key, err)
		}
	}

	connection := newPublicationADSClient(t, publisher.Publisher)
	stream, err := discoveryv3.NewAggregatedDiscoveryServiceClient(connection).DeltaAggregatedResources(ctx, grpc.WaitForReady(true))
	if err != nil {
		t.Fatalf("open AI Delta ADS: %v", err)
	}

	err = stream.Send(&discoveryv3.DeltaDiscoveryRequest{
		Node:    &corev3.Node{Id: "key-rotation", Cluster: aidataplane.SharedDataPlaneCluster},
		TypeUrl: aidataplane.ResourceType, ResourceNamesSubscribe: []string{"*"},
	})
	if err != nil {
		t.Fatalf("subscribe AI Delta ADS: %v", err)
	}

	initial, err := stream.Recv()
	if err != nil || len(initial.GetResources()) != 4 {
		t.Fatalf("receive initial AI resources: %d, %v, want three topology resources and one key", len(initial.GetResources()), err)
	}

	if err := stream.Send(&discoveryv3.DeltaDiscoveryRequest{TypeUrl: aidataplane.ResourceType, ResponseNonce: initial.Nonce}); err != nil {
		t.Fatalf("ack initial AI resources: %v", err)
	}

	rotated := first.DeepCopy()
	rotated.Name = "key-new"
	rotated.Spec.KeyHash = "sha256:" + strings.Repeat("b", 64)
	fixtures.consumerKeys.Items = []gatewayv1alpha1.ConsumerKey{*rotated}
	setTestResources(t, reconciler, fixtures)
	if _, err := reconciler.Reconcile(ctx, request); err != nil {
		t.Fatalf("publish rotated key: %v", err)
	}

	response, err := stream.Recv()
	if err != nil || len(response.GetResources()) != 1 || !slices.Equal(response.GetRemovedResources(), []string{"consumer-key/team-a/key-old"}) {
		t.Fatalf("ConsumerKey rotation delta = %v, %v, want one changed key and removal of the old key", response, err)
	}

	var resource aidataplanev1.Resource
	if err := response.Resources[0].Resource.UnmarshalTo(&resource); err != nil {
		t.Fatalf("decode rotated ConsumerKey: %v", err)
	}

	if resource.GetName() != "consumer-key/team-a/key-new" || resource.GetConsumerKey().GetKeyHash() != strings.Repeat("b", 64) {
		t.Error("rotated delta did not carry the new key identity and hash")
	}

	if publisher.httpCalls != 1 || publisher.aiCalls != 1 {
		t.Errorf("topology publish calls HTTP/AI = %d/%d, want only initial publication", publisher.httpCalls, publisher.aiCalls)
	}
}

func (p *countedTopologyPublisher) PublishTopology(
	ctx context.Context,
	http dataplane.Config,
	ai *aidataplane.Config,
	resources map[string]dataplane.AIResource,
) (error, error) {
	p.httpCalls++
	if ai != nil {
		p.aiCalls++
	}

	return p.Publisher.PublishTopology(ctx, http, ai, resources)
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

func receivePublishedPublicRoutes(t *testing.T, connection *grpc.ClientConn) *routev3.RouteConfiguration {
	t.Helper()

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	stream, err := discoveryv3.NewAggregatedDiscoveryServiceClient(connection).DeltaAggregatedResources(ctx, grpc.WaitForReady(true))
	if err != nil {
		t.Fatalf("DeltaAggregatedResources() error = %v", err)
	}

	if err := stream.Send(&discoveryv3.DeltaDiscoveryRequest{
		Node:    &corev3.Node{Id: "publication-regression", Cluster: "ingate-shared-data-plane"},
		TypeUrl: resourcev3.RouteType,
	}); err != nil {
		t.Fatalf("ADS Send(public routes) error = %v", err)
	}

	response, err := stream.Recv()
	if err != nil {
		t.Fatalf("ADS Recv(public routes) error = %v", err)
	}

	for _, resource := range response.Resources {
		var routes routev3.RouteConfiguration
		if err := resource.Resource.UnmarshalTo(&routes); err != nil {
			t.Fatalf("UnmarshalTo(published routes) error = %v", err)
		}

		if routes.Name == "route/8080" {
			return &routes
		}
	}

	t.Fatal("ADS response is missing public route/8080")

	return nil
}

func TestCompileGroupsHostsByPort(t *testing.T) {
	gateways := []gatewayv1alpha1.Gateway{
		gatewayResource("second", 2, listener("http", 8080, "b.example.com")),
		gatewayResource("first", 1,
			listener("admin", 9090, ""),
			listener("http", 8080, "a.example.com"),
		),
	}
	routes := []gatewayv1alpha1.HTTPRoute{
		routeResource("missing", 1, "first", "http", "unknown", gatewayv1alpha1.PathMatchPrefix),
		routeResource("valid", 2, "second", "http", "backend", gatewayv1alpha1.PathMatchExact),
	}
	backends := []gatewayv1alpha1.Backend{backendResource("backend")}

	got := compile(resolve(gateways, compileTestObjects(routes, compileHTTPRoute), compileTestBackends(backends)))
	want := dataplane.Config{
		Listeners: []dataplane.Listener{
			{
				Port: 8080,
				Hosts: []dataplane.Host{
					{
						Name:     "gateway/first/listener/http",
						Hostname: "a.example.com",
						Routes: []dataplane.Route{{
							Name:     "missing/rule/0/match/0",
							PathType: dataplane.PathMatchPrefix,
							Path:     "/api",
						}},
					},
					{
						Name:     "gateway/second/listener/http",
						Hostname: "b.example.com",
						Routes: []dataplane.Route{{
							Name:        "valid/rule/0/match/0",
							PathType:    dataplane.PathMatchExact,
							Path:        "/api",
							BackendName: "backend",
						}},
					},
				},
			},
			{
				Port:  9090,
				Hosts: []dataplane.Host{{Name: "gateway/first/listener/admin"}},
			},
		},
		Backends: []dataplane.Backend{{
			Name: "backend",
			Endpoints: []dataplane.Endpoint{{
				Address: "127.0.0.1", Port: 8081, Weight: 1,
			}},
		}},
	}

	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("compile(resolve(two Gateways, one missing Backend)) mismatch (-want +got):\n%s", diff)
	}
}

func TestCompileEmpty(t *testing.T) {
	got := compile(resolve(nil, nil, nil))
	if diff := cmp.Diff(dataplane.Config{}, got); diff != "" {
		t.Errorf("compile(resolve(empty resources)) mismatch (-want +got):\n%s", diff)
	}
}

func TestCompileNormalizesPathPrefix(t *testing.T) {
	route := routeResource("api", 1, "edge", "http", "backend", gatewayv1alpha1.PathMatchPrefix)
	route.Spec.Rules[0].Matches[0].Path.Value = "/api/"

	config := compile(resolve(
		[]gatewayv1alpha1.Gateway{gatewayResource("edge", 1, listener("http", 8080, ""))},
		compileTestObjects([]gatewayv1alpha1.HTTPRoute{route}, compileHTTPRoute),
		compileTestBackends([]gatewayv1alpha1.Backend{backendResource("backend")}),
	))
	want := []dataplane.Listener{{
		Port: 8080,
		Hosts: []dataplane.Host{{
			Name: "gateway/edge/listener/http",
			Routes: []dataplane.Route{{
				Name: "api/rule/0/match/0", PathType: dataplane.PathMatchPrefix,
				Path: "/api", BackendName: "backend",
			}},
		}},
	}}

	if diff := cmp.Diff(want, config.Listeners); diff != "" {
		t.Errorf("compile(PathPrefix /api/) listeners mismatch (-want +got):\n%s", diff)
	}
}

func TestCompileHTTPRouteSharesRateLimitAcrossMatches(t *testing.T) {
	route := routeResource("orders", 1, "edge", "http", "backend", gatewayv1alpha1.PathMatchPrefix)
	route.Namespace, route.Generation = "team-a", 7
	route.Spec.Rules[0].Matches = append(route.Spec.Rules[0].Matches, gatewayv1alpha1.HTTPRouteMatch{})
	route.Spec.RateLimit = &gatewayv1alpha1.RateLimitConfig{
		FailureMode: gatewayv1alpha1.RateLimitFailureModeFailClosed,
		Rules: []gatewayv1alpha1.RateLimitRule{
			{Name: "steady", Metric: gatewayv1alpha1.RateLimitMetricRequests, Window: gatewayv1alpha1.RateLimitWindowMinute, Limit: 100},
			{Name: "burst", Metric: gatewayv1alpha1.RateLimitMetricRequests, Window: gatewayv1alpha1.RateLimitWindowSecond, Limit: 5},
		},
	}
	first := compileHTTPRoute(&route)
	route.Generation++
	next := compileHTTPRoute(&route)
	if diff := cmp.Diff(first.rules[0].matches, next.rules[0].matches); diff != "" {
		t.Errorf("generation-only update changed compiled matches (-want +got):\n%s", diff)
	}

	parent := gatewayResource("edge", 1, listener("http", 8080, ""))
	parent.Namespace = route.Namespace
	backend := backendResource("backend")
	backend.Namespace = route.Namespace

	config := compile(resolve([]gatewayv1alpha1.Gateway{parent}, []*httpRoute{compileHTTPRoute(&route)},
		compileTestBackends([]gatewayv1alpha1.Backend{backend})))
	route.Spec.RateLimit.Rules[0].Limit = 1

	want := &dataplane.RouteRateLimit{
		Namespace: "team-a", Name: "orders",
		RateLimitConfig: gatewayapi.RateLimitConfig{
			FailureMode: gatewayapi.RateLimitFailureModeFailClosed,
			Rules: []gatewayapi.RateLimitRule{
				{Name: "steady", Metric: gatewayapi.RateLimitMetricRequests, Window: gatewayapi.RateLimitWindowMinute, Limit: 100},
				{Name: "burst", Metric: gatewayapi.RateLimitMetricRequests, Window: gatewayapi.RateLimitWindowSecond, Limit: 5},
			},
		},
	}
	matches := config.Listeners[0].Hosts[0].Routes
	if len(matches) != 2 {
		t.Fatalf("compile HTTPRoute matches = %d, want 2", len(matches))
	}

	for _, match := range matches {
		if diff := cmp.Diff(want, match.RateLimit); diff != "" {
			t.Errorf("compile HTTPRoute match %q rate limit (-want +got):\n%s", match.Name, diff)
		}
	}
}

// compile 为测试组装完整 HTTP 参考结果；生产发布从已收敛的入口集合组装。
func compile(result resolution) dataplane.Config {
	config := dataplane.Config{Listeners: compileHTTPListeners(result)}
	for _, backend := range result.backends {
		config.Backends = append(config.Backends, backend.httpBackend())
	}

	return config
}

func TestEntryGraphRecoversMissingReferencesAndGatewayOwnership(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fixtures := twoEntryFixtures()
		missing := *fixtures.gateways.Items[0].DeepCopy()
		fixtures.gateways.Items = nil
		network := fixtures.backends.Items[0]
		fixtures.backends.Items = fixtures.backends.Items[1:]
		s, producers := newCompilationTestSource(t, fixtures)
		startCompilationTestSource(t, s)
		synctest.Wait()

		assertEntryConfigs(t, s, fixtures)

		// 另一个 Namespace 的同名 Gateway 不得满足父引用。
		other := *missing.DeepCopy()
		other.Namespace = "team-b"
		fixtures.gateways.Items = append(fixtures.gateways.Items, other)
		producers[reflect.TypeFor[*gatewayv1alpha1.Gateway]()].Add(other.DeepCopy())
		synctest.Wait()

		assertEntryConfigs(t, s, fixtures)

		fixtures.gateways.Items = append(fixtures.gateways.Items, missing)
		producers[reflect.TypeFor[*gatewayv1alpha1.Gateway]()].Add(missing.DeepCopy())
		producers[reflect.TypeFor[*gatewayv1alpha1.Gateway]()].Delete(other.DeepCopy())
		fixtures.gateways.Items = fixtures.gateways.Items[1:]
		synctest.Wait()

		assertEntryConfigs(t, s, fixtures)
		ai, err := s.readPublication().aiConfig()
		if err != nil || len(ai.Backends) != 0 {
			t.Fatalf("missing network protocol bindings/error = %+v/%v, want empty and nil", ai.Backends, err)
		}

		fixtures.backends.Items = append(fixtures.backends.Items, network)
		producers[reflect.TypeFor[*gatewayv1alpha1.Backend]()].Add(network.DeepCopy())
		synctest.Wait()

		assertEntryConfigs(t, s, fixtures)
		ai, err = s.readPublication().aiConfig()
		if err != nil || len(ai.Backends) != 1 {
			t.Fatalf("recovered protocol bindings/error = %+v/%v, want one and nil", ai.Backends, err)
		}

		contender := *missing.DeepCopy()
		contender.Name = "later"
		contender.CreationTimestamp = metav1.NewTime(missing.CreationTimestamp.Add(time.Second))
		fixtures.gateways.Items = append(fixtures.gateways.Items, contender)
		producers[reflect.TypeFor[*gatewayv1alpha1.Gateway]()].Add(contender.DeepCopy())
		synctest.Wait()

		assertEntryConfigs(t, s, fixtures)
		if len(s.readPublication().http.gatewayConflicts) != 1 {
			t.Fatal("conflicting Gateway was not rejected")
		}

		producers[reflect.TypeFor[*gatewayv1alpha1.Gateway]()].Delete(missing.DeepCopy())
		fixtures.gateways.Items = fixtures.gateways.Items[1:]
		synctest.Wait()

		assertEntryConfigs(t, s, fixtures)
		if len(s.readPublication().http.gatewayConflicts) != 0 || s.readPublication().http.gateways[0].Name != "later" {
			t.Error("deleting prior owner did not admit waiting Gateway")
		}
	})
}

func TestEntryGraphChecksAICollisionsWithinEachEntry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fixtures := twoEntryFixtures()
		mcp := &fixtures.mcpRoutes.Items[0]
		mcp.Spec.Path = new("/v1/responses")
		mcp.Spec.ParentRefs[0].SectionName = "ops"
		s, producers := newCompilationTestSource(t, fixtures)
		startCompilationTestSource(t, s)
		synctest.Wait()

		// 模型入口在 api，MCP 在 ops；相同路径不构成跨入口冲突。
		assertEntryConfigs(t, s, fixtures)

		mcp.Spec.ParentRefs = []gatewayv1alpha1.ParentReference{{Name: "public"}, {Name: "public", SectionName: "api"}}
		producers[reflect.TypeFor[*gatewayv1alpha1.MCPRoute]()].Modify(mcp.DeepCopy())
		synctest.Wait()

		p := s.readPublication()

		ai, err := p.aiConfig()
		if err != nil {
			t.Fatalf("same-entry AI collision failed cluster-wide: %v", err)
		}

		if got := len(p.httpConfig().Listeners); got != 2 {
			t.Errorf("HTTP listeners during AI collision = %d, want 2", got)
		}

		var attached []string
		for _, table := range p.tables {
			if table.mcps["team-a/tools"] != nil {
				attached = append(attached, table.entry.listener.Name)
			}
		}

		if !slices.Equal(attached, []string{"ops"}) {
			t.Errorf("AI collision attached MCP route to %v, want only non-conflicting listener [ops]", attached)
		}

		if len(ai.Listeners) != 2 || len(ai.Listeners[0].Hosts[0].MCPRoutes) != 0 || len(ai.Listeners[1].Hosts[0].MCPRoutes) != 1 {
			t.Errorf("AI config during collision = %+v, want api without MCP and ops with MCP", ai.Listeners)
		}

		mcp.Spec.Path = new("/mcp")
		producers[reflect.TypeFor[*gatewayv1alpha1.MCPRoute]()].Modify(mcp.DeepCopy())
		synctest.Wait()

		assertEntryConfigs(t, s, fixtures)
	})
}

func TestListenerCertificateValidityBoundaries(t *testing.T) {
	const hostname = "api.example.com"
	starts := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	expires := starts.Add(time.Hour)
	certificate := &credentialSecret{
		key: types.NamespacedName{Namespace: "team-a", Name: "edge"},
		tls: &dataplane.ListenerTLSSettings{Name: "tls/team-a/edge"},
		leaf: &x509.Certificate{
			DNSNames:  []string{hostname},
			NotBefore: starts.Add(-time.Hour),
			NotAfter:  expires.Add(time.Hour),
		},
		notBefore: starts,
		notAfter:  expires,
	}
	secrets := map[string]*credentialSecret{certificate.ResourceName(): certificate}
	entry := &entryTable{entry: &listenerEntry{
		origin: metav1.ObjectMeta{Namespace: "team-a", Name: "public"},
		listener: gatewayv1alpha1.Listener{
			Name: "https", Protocol: gatewayv1alpha1.ProtocolHTTPS, Port: 443, Hostname: hostname,
			TLS: &gatewayv1alpha1.ListenerTLSConfig{
				CertificateRefs: []gatewayv1alpha1.SecretObjectReference{{Name: "edge"}},
			},
		},
	}}

	for _, tt := range []struct {
		name      string
		now       time.Time
		nextCheck time.Time
		published bool
	}{
		{name: "not yet valid", now: starts.Add(-time.Second), nextCheck: starts},
		{name: "valid", now: starts, nextCheck: expires, published: true},
		{name: "expired", now: expires},
	} {
		t.Run(tt.name, func(t *testing.T) {
			certificates, nextCheck := listenerCertificates([]*entryTable{entry}, secrets, tt.now)
			if published := certificates[entry.entry.ResourceName()] != nil; published != tt.published {
				t.Errorf("published = %t, want %t", published, tt.published)
			}

			if !nextCheck.Equal(tt.nextCheck) {
				t.Errorf("next check = %v, want %v", nextCheck, tt.nextCheck)
			}
		})
	}
}

func twoEntryFixtures() resourceFixtures {
	fixtures := aiResourceSnapshot()
	fixtures.gateways.Items[0].Spec.Listeners = append(fixtures.gateways.Items[0].Spec.Listeners, listener("ops", 9090, "ops.example.com"))
	for i, section := range []string{"api", "api", "ops"} {
		name := []string{"ordinary", "other", "operations"}[i]
		route := routeResource(name, int64(i+3), "public", section, "model-network", gatewayv1alpha1.PathMatchPrefix)
		route.Namespace = "team-a"
		if section == "ops" {
			route.Spec.Rules[0].BackendRefs[0].Name = "tools-network"
		}

		fixtures.httpRoutes.Items = append(fixtures.httpRoutes.Items, route)
	}

	return fixtures
}

func assertEntryConfigs(t *testing.T, s *compilationSource, fixtures resourceFixtures) {
	t.Helper()
	want := fixtures.compiled()
	wantHTTP := compile(resolve(want.gateways.Items, want.httpRoutes, want.backends))
	p := s.readPublication()
	gotHTTP := p.httpConfig()

	if diff := cmp.Diff(wantHTTP, gotHTTP); diff != "" {
		t.Fatalf("entry HTTP mismatch (-want +got):\n%s", diff)
	}

	wantAI, err := compileAI(want)
	if err != nil {
		t.Fatalf("compileAI(reference) error = %v, want nil", err)
	}

	gotAI, err := p.aiConfig()
	if err != nil {
		t.Fatalf("aiConfig() error = %v, want nil", err)
	}

	if diff := cmp.Diff(wantAI, gotAI); diff != "" {
		t.Fatalf("entry AI mismatch (-want +got):\n%s", diff)
	}
}

func TestDisabledHTTPSListenerExcludedFromAICompilation(t *testing.T) {
	fixtures := aiResourceSnapshot()
	httpsListener := listener("secure", 443, "secure.example.com")
	httpsListener.Protocol = gatewayv1alpha1.ProtocolHTTPS
	httpsListener.TLS = &gatewayv1alpha1.ListenerTLSConfig{
		CertificateRefs: []gatewayv1alpha1.SecretObjectReference{{Name: "missing-tls"}},
	}
	fixtures.gateways.Items[0].Spec.Listeners = []gatewayv1alpha1.Listener{httpsListener}
	fixtures.modelRoutes.Items[0].Spec.ParentRefs = []gatewayv1alpha1.ParentReference{{Name: "public", SectionName: "secure"}}
	fixtures.mcpRoutes.Items[0].Spec.ParentRefs = []gatewayv1alpha1.ParentReference{{Name: "public", SectionName: "secure"}}

	s := newCompilationSource(nil)
	loadTestObjects(s.gateways, fixtures.gateways.Items, projectGateway)
	loadTestObjects(s.backends, fixtures.backends.Items, compileNetworkBackend)
	loadTestObjects(s.aiBackends, fixtures.aiBackends.Items, compileModelBackend)
	loadTestObjects(s.modelRoutes, fixtures.modelRoutes.Items, compileModelRoute)
	loadTestObjects(s.mcpRoutes, fixtures.mcpRoutes.Items, compileMCPRoute)
	loadTestObjects(s.mcpBackends, fixtures.mcpBackends.Items, compileMCPBackend)

	missingCert := compilePublication(s.snapshot(), time.Now(), true)
	if missingCert.aiErr != nil {
		t.Fatalf("compilePublication(missing HTTPS cert) aiErr = %v", missingCert.aiErr)
	}

	if len(missingCert.ai.Listeners) != 0 || len(missingCert.ai.Backends) != 0 || len(missingCert.ai.NetworkBackends) != 0 {
		t.Errorf("compilePublication(missing HTTPS cert) AI = %+v, want empty", missingCert.ai)
	}

	resources, err := missingCert.aiResources()
	if err != nil || len(resources) != 0 {
		t.Errorf("aiResources(missing HTTPS cert) = (%v, %v), want empty", resources, err)
	}

	// 即使存在有效证书，当发布器不支持 HTTPS（非安全 ADS）时也不得向 AI 数据面输出 HTTPS 入口。
	entry := listenerEntry{origin: fixtures.gateways.Items[0].ObjectMeta, listener: httpsListener}
	active := activeAIGateways(
		[]*gatewayv1alpha1.Gateway{&fixtures.gateways.Items[0]},
		map[string]*dataplane.ListenerTLSSettings{entry.ResourceName(): {Name: "tls/team-a/edge"}},
		false,
	)
	if len(active) != 0 {
		t.Errorf("activeAIGateways(httpsSupported=false) = %+v, want none", active)
	}
}
