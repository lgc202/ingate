package xds

import (
	"bytes"
	"context"
	"log/slog"
	"maps"
	"net"
	"slices"
	"testing"
	"time"

	corev3 "github.com/envoyproxy/go-control-plane/envoy/config/core/v3"
	routev3 "github.com/envoyproxy/go-control-plane/envoy/config/route/v3"
	discoveryv3 "github.com/envoyproxy/go-control-plane/envoy/service/discovery/v3"
	cachev3 "github.com/envoyproxy/go-control-plane/pkg/cache/v3"
	resourcev3 "github.com/envoyproxy/go-control-plane/pkg/resource/v3"
	"github.com/go-logr/logr"
	statuspb "google.golang.org/genproto/googleapis/rpc/status"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"

	"github.com/lgc202/ingate/internal/controllermanager/dataplane"
	"github.com/lgc202/ingate/internal/pkg/aidataplane"
)

// callbackLogWriter 适配异步日志与测试断言；超时或取消后不阻塞 ADS 清理。
// 对象只用于一次 ADS 测试，Context 由该测试创建和取消，gRPC 停止后不再复用。
// io.Writer 的固定签名没有 Context 参数，因此在此保存该次测试的截止时间。
type callbackLogWriter struct {
	ctx  context.Context //nolint:containedctx // 单次 ADS 测试的 io.Writer 适配，生命周期由测试取消并等待 gRPC 退出。
	logs chan string
}

func (w callbackLogWriter) Write(data []byte) (int, error) {
	select {
	case w.logs <- string(data):
		return len(data), nil
	case <-w.ctx.Done():
		return 0, w.ctx.Err()
	}
}

func TestServerLifecycle(t *testing.T) {
	publisher := NewPublisher("", "", nil)
	server := NewServer("127.0.0.1:0", publisher, logr.Discard())
	if !server.NeedLeaderElection() {
		t.Error("NeedLeaderElection() = false, want true")
	}

	if err := server.CheckReady(nil); err == nil {
		t.Error("CheckReady(before Start) error = nil, want not listening")
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	finished := make(chan error, 1)
	go func() { finished <- server.Start(ctx) }()

	deadline := time.After(2 * time.Second)
	for !server.listening.Load() {
		select {
		case err := <-finished:
			t.Fatalf("Start() exited before listening: %v", err)
		case <-deadline:
			t.Fatal("Start() did not begin listening within 2s")
		case <-time.After(10 * time.Millisecond):
		}
	}

	if err := server.CheckReady(nil); err == nil {
		t.Error("CheckReady(before initial Publish) error = nil, want missing configuration")
	}

	if httpErr, aiErr := publisher.PublishTopology(ctx, dataplane.Config{}, nil, nil); httpErr != nil || aiErr != nil {
		t.Fatalf("PublishTopology(empty HTTP) errors = %v / %v, want nil", httpErr, aiErr)
	}

	if err := server.CheckReady(nil); err == nil {
		t.Error("CheckReady(before AI Proxy configuration) error = nil, want missing AI Proxy configuration")
	}

	ai := emptyAIConfig()
	if httpErr, aiErr := publisher.PublishTopology(ctx, dataplane.Config{}, &ai, nil); httpErr != nil || aiErr != nil {
		t.Fatalf("PublishTopology(empty AI) errors = %v / %v, want nil", httpErr, aiErr)
	}

	if err := server.CheckReady(nil); err != nil {
		t.Errorf("CheckReady(after initial Publish) error = %v, want nil", err)
	}

	cancel()
	select {
	case err := <-finished:
		if err != nil {
			t.Errorf("Start(after cancellation) error = %v, want nil", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Start() did not stop within 2s after cancellation")
	}

	if err := server.CheckReady(nil); err == nil {
		t.Error("CheckReady(after Stop) error = nil, want not listening")
	}
}

func TestServerStartReportsBindError(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("net.Listen() error = %v, want nil", err)
	}

	t.Cleanup(func() { _ = listener.Close() })

	server := NewServer(listener.Addr().String(), NewPublisher("", "", nil), logr.Discard())
	if err := server.Start(context.Background()); err == nil {
		t.Error("Start(occupied address) error = nil, want bind error")
	}
}

func TestADSStreamsPublishedResources(t *testing.T) {
	publisher := NewPublisher("", "", nil)
	config := dataplane.Config{
		Listeners: []dataplane.Listener{{
			Port: 8080,
			Hosts: []dataplane.Host{{
				Name:     "gateway/main/listener/http",
				Hostname: "example.com",
				Routes: []dataplane.Route{{
					Name:        "api",
					PathType:    dataplane.PathMatchPrefix,
					Path:        "/api",
					BackendName: "backend",
				}},
			}},
		}},
		Backends: []dataplane.Backend{{
			Name: "backend",
			Endpoints: []dataplane.Endpoint{{
				Address: "192.0.2.1",
				Port:    9000,
				Weight:  1,
			}},
		}},
	}

	if httpErr, aiErr := publisher.PublishTopology(context.Background(), config, nil, nil); httpErr != nil || aiErr != nil {
		t.Fatalf("PublishTopology(config) errors = %v / %v, want nil", httpErr, aiErr)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	logs := make(chan string, 1)
	logger := logr.FromSlogHandler(slog.NewJSONHandler(callbackLogWriter{ctx: ctx, logs: logs}, &slog.HandlerOptions{
		Level: slog.LevelDebug,
	}))
	client := newTestADSClient(t, publisher, logger)

	stream, err := client.DeltaAggregatedResources(ctx)
	if err != nil {
		t.Fatalf("DeltaAggregatedResources() error = %v, want nil", err)
	}

	for _, request := range []struct {
		typeURL string
		name    string
	}{
		{resourcev3.ClusterType, ""},
		{resourcev3.EndpointType, "backend/backend"},
		{resourcev3.ListenerType, ""},
		{resourcev3.RouteType, "route/8080"},
	} {
		message := &discoveryv3.DeltaDiscoveryRequest{
			Node:    &corev3.Node{Id: "envoy-1", Cluster: sharedDataPlaneCluster},
			TypeUrl: request.typeURL,
		}
		if request.name != "" {
			message.ResourceNamesSubscribe = []string{request.name}
		}

		if err := stream.Send(message); err != nil {
			t.Fatalf("ADS Send(%s) error = %v, want nil", request.typeURL, err)
		}

		response, err := stream.Recv()
		if err != nil {
			t.Fatalf("ADS Recv(%s) error = %v, want nil", request.typeURL, err)
		}

		if got := response.TypeUrl; got != request.typeURL {
			t.Errorf("ADS Recv(%s) type = %q, want %q", request.typeURL, got, request.typeURL)
		}

		if got := len(response.Resources); got != 1 {
			t.Errorf("ADS Recv(%s) resources = %d, want 1", request.typeURL, got)
		}

		feedback := &discoveryv3.DeltaDiscoveryRequest{
			TypeUrl:       request.typeURL,
			ResponseNonce: response.Nonce,
		}
		if err := stream.Send(feedback); err != nil {
			t.Fatalf("ADS Send(ACK %s) = %v", request.typeURL, err)
		}

		record := receiveCallbackLog(t, ctx, logs)
		if record["result"] != "ack" || record["system_version"] != response.SystemVersionInfo ||
			record["nonce"] != response.Nonce || record["node_id"] != "envoy-1" {
			t.Errorf("ADS ACK log = %v, want current response and envoy-1", record)
		}

		if request.typeURL == resourcev3.RouteType {
			config.Listeners[0].Hosts[0].Routes[0].Path = "/v2/api"
			publishTestSnapshot(t, publisher, config)

			rejected, err := stream.Recv()
			if err != nil {
				t.Fatalf("Delta ADS Recv(before NACK) error = %v", err)
			}

			if rejected.TypeUrl != resourcev3.RouteType || rejected.Nonce == response.Nonce {
				t.Fatalf("Delta ADS(response to reject) = %v, want new RDS response", rejected)
			}

			feedback.ResponseNonce = rejected.Nonce
			feedback.ErrorDetail = &statuspb.Status{Code: 3, Message: "invalid route configuration"}
			if err := stream.Send(feedback); err != nil {
				t.Fatalf("ADS Send(NACK) = %v", err)
			}

			record := receiveCallbackLog(t, ctx, logs)
			if record["result"] != "nack" || record["system_version"] != rejected.SystemVersionInfo ||
				record["error_code"] != float64(3) || record["error_message"] != "invalid route configuration" {
				t.Errorf("ADS NACK log = %v, want rejected response, error code and message", record)
			}

			config.Listeners[0].Hosts[0].Routes[0].Path = "/v3/api"
			publishTestSnapshot(t, publisher, config)

			update, err := stream.Recv()
			if err != nil {
				t.Fatalf("Delta ADS Recv(after NACK) error = %v", err)
			}

			if update.TypeUrl != resourcev3.RouteType || len(update.Resources) != 1 || update.Resources[0].Name != "route/8080" {
				t.Errorf("Delta ADS(after NACK) = %v, want changed route/8080 on the same stream", update)
			}
		}
	}
}

func newTestADSClient(t *testing.T, publisher *Publisher, logger logr.Logger) discoveryv3.AggregatedDiscoveryServiceClient {
	t.Helper()
	listener := bufconn.Listen(1 << 20)
	server := NewServer("", publisher, logger).newGRPCServer(t.Context())
	finished := make(chan error, 1)
	go func() { finished <- server.Serve(listener) }()
	t.Cleanup(func() {
		server.Stop()
		_ = listener.Close()
		if err := <-finished; err != nil {
			t.Errorf("gRPC Serve() after Stop = %v, want nil", err)
		}
	})

	conn, err := grpc.NewClient(
		"passthrough:///bufnet",
		grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) {
			return listener.DialContext(ctx)
		}),
	)
	if err != nil {
		t.Fatalf("grpc.NewClient(bufconn) error = %v, want nil", err)
	}

	t.Cleanup(func() { _ = conn.Close() })

	return discoveryv3.NewAggregatedDiscoveryServiceClient(conn)
}

func receiveCallbackLog(t *testing.T, ctx context.Context, logs <-chan string) map[string]any {
	t.Helper()
	select {
	case log := <-logs:
		return readCallbackLog(t, bytes.NewBufferString(log))
	case <-ctx.Done():
		t.Fatalf("ADS feedback was not observed: %v", ctx.Err())
		return nil
	}
}

func emptyAIConfig() aidataplane.Config {
	return aidataplane.Config{
		FormatVersion:   aidataplane.FormatVersionV1,
		Listeners:       []aidataplane.Listener{},
		Backends:        []aidataplane.Backend{},
		NetworkBackends: []aidataplane.NetworkBackend{},
	}
}

func TestDeltaADSUpdatesDeletesAndResumes(t *testing.T) {
	config := twoPortConfig()
	publisher := NewPublisher("", "", nil)
	initial := publishTestSnapshot(t, publisher, config)
	client := newTestADSClient(t, publisher, logr.Discard())
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	streamCtx, closeStream := context.WithCancel(ctx)
	defer closeStream()
	stream, err := client.DeltaAggregatedResources(streamCtx)
	if err != nil {
		t.Fatalf("DeltaAggregatedResources(initial) error = %v", err)
	}

	sendTestDelta(t, stream, &discoveryv3.DeltaDiscoveryRequest{
		Node:                   &corev3.Node{Id: "delta-envoy", Cluster: sharedDataPlaneCluster},
		TypeUrl:                resourcev3.RouteType,
		ResourceNamesSubscribe: []string{"*"},
	})
	first := receiveTestDelta(t, stream)
	versions := maps.Clone(initial.GetVersionMap(resourcev3.RouteType))
	if len(first.Resources) != 2 || len(first.RemovedResources) != 0 {
		t.Fatalf("Delta ADS(initial RDS) resources/removals = %d/%v, want 2/[]", len(first.Resources), first.RemovedResources)
	}

	for _, resource := range first.Resources {
		if resource.Version == "" || resource.Version != versions[resource.Name] || resource.Resource == nil {
			t.Errorf("Delta ADS(initial RDS %q) version/payload = %q/%v, want native version and payload", resource.Name, resource.Version, resource.Resource)
		}
	}

	sendTestDelta(t, stream, &discoveryv3.DeltaDiscoveryRequest{TypeUrl: resourcev3.RouteType, ResponseNonce: first.Nonce})
	config.Listeners[0].Hosts[0].Routes[0].Path = "/v2/orders"
	changed := publishTestSnapshot(t, publisher, config)

	update := receiveTestDelta(t, stream)
	if len(update.Resources) != 1 || update.Resources[0].Name != "route/8080" || len(update.RemovedResources) != 0 {
		t.Fatalf("Delta ADS(changed 8080) = %v, want only route/8080 and no removal", update)
	}

	resource := update.Resources[0]
	if resource.Version == versions[resource.Name] || resource.Version != changed.GetVersionMap(resourcev3.RouteType)[resource.Name] {
		t.Error("Delta ADS(changed 8080) did not use the changed native resource version")
	}

	var routes routev3.RouteConfiguration
	if err := resource.Resource.UnmarshalTo(&routes); err != nil {
		t.Fatalf("UnmarshalTo(changed RDS) error = %v", err)
	}

	if got := routes.VirtualHosts[0].Routes[0].Match.GetPathSeparatedPrefix(); got != "/v2/orders" {
		t.Errorf("Delta ADS(changed RDS) path = %q, want /v2/orders", got)
	}

	versions[resource.Name] = resource.Version
	sendTestDelta(t, stream, &discoveryv3.DeltaDiscoveryRequest{TypeUrl: resourcev3.RouteType, ResponseNonce: update.Nonce})

	// 同内容发布不能排入多余响应；随后修改另一个端口，下一包必须只含 9090。
	publishTestSnapshot(t, publisher, config)
	config.Listeners[1].Hosts[0].Routes[0].Path = "/v2/operations"
	publishTestSnapshot(t, publisher, config)

	other := receiveTestDelta(t, stream)
	if len(other.Resources) != 1 || other.Resources[0].Name != "route/9090" || len(other.RemovedResources) != 0 {
		t.Fatalf("Delta ADS(unchanged then changed 9090) = %v, want only route/9090", other)
	}

	versions[other.Resources[0].Name] = other.Resources[0].Version
	closeStream()

	// 断线期间删除 8080 并修改 9090；重连须依据客户端实际持有的版本对账。
	config.Listeners = config.Listeners[1:]
	config.Backends = config.Backends[1:]
	config.Listeners[0].Hosts[0].Routes[0].Path = "/v3/operations"
	current := publishTestSnapshot(t, publisher, config)
	resumed, err := client.DeltaAggregatedResources(ctx)
	if err != nil {
		t.Fatalf("DeltaAggregatedResources(reconnect) error = %v", err)
	}

	sendTestDelta(t, resumed, &discoveryv3.DeltaDiscoveryRequest{
		Node:                    &corev3.Node{Id: "delta-envoy", Cluster: sharedDataPlaneCluster},
		TypeUrl:                 resourcev3.RouteType,
		ResourceNamesSubscribe:  []string{"*"},
		InitialResourceVersions: versions,
	})
	catchup := receiveTestDelta(t, resumed)
	if len(catchup.Resources) != 1 || catchup.Resources[0].Name != "route/9090" ||
		catchup.Resources[0].Version != current.GetVersionMap(resourcev3.RouteType)["route/9090"] ||
		!slices.Equal(catchup.RemovedResources, []string{"route/8080"}) {
		t.Fatalf("Delta ADS(reconnect) = %v, want changed 9090 and removed 8080", catchup)
	}

	sendTestDelta(t, resumed, &discoveryv3.DeltaDiscoveryRequest{TypeUrl: resourcev3.RouteType, ResponseNonce: catchup.Nonce})
	publishTestSnapshot(t, publisher, dataplane.Config{})

	deleted := receiveTestDelta(t, resumed)
	if len(deleted.Resources) != 0 || !slices.Equal(deleted.RemovedResources, []string{"route/9090"}) {
		t.Errorf("Delta ADS(withdraw all) = %v, want only removed route/9090", deleted)
	}
}

func TestDeltaADSRespectsNamedSubscriptions(t *testing.T) {
	config := twoPortConfig()
	publisher := NewPublisher("", "", nil)
	publishTestSnapshot(t, publisher, config)
	client := newTestADSClient(t, publisher, logr.Discard())
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	stream, err := client.DeltaAggregatedResources(ctx)
	if err != nil {
		t.Fatalf("DeltaAggregatedResources(named EDS) error = %v", err)
	}

	sendTestDelta(t, stream, &discoveryv3.DeltaDiscoveryRequest{
		Node:                   &corev3.Node{Id: "delta-envoy", Cluster: sharedDataPlaneCluster},
		TypeUrl:                resourcev3.EndpointType,
		ResourceNamesSubscribe: []string{"backend/orders"},
	})
	first := receiveTestDelta(t, stream)
	if len(first.Resources) != 1 || first.Resources[0].Name != "backend/orders" {
		t.Fatalf("Delta ADS(named EDS) = %v, want only backend/orders", first)
	}

	sendTestDelta(t, stream, &discoveryv3.DeltaDiscoveryRequest{TypeUrl: resourcev3.EndpointType, ResponseNonce: first.Nonce})
	// 未订阅的 operations 变化不能发包；随后 orders 变化才应产生下一包。
	config.Backends[1].Endpoints[0].Address = "192.0.2.10"
	publishTestSnapshot(t, publisher, config)
	config.Backends[0].Endpoints[0].Address = "192.0.2.11"
	changed := publishTestSnapshot(t, publisher, config)

	update := receiveTestDelta(t, stream)
	if len(update.Resources) != 1 || update.Resources[0].Name != "backend/orders" ||
		update.Resources[0].Version != changed.GetVersionMap(resourcev3.EndpointType)["backend/orders"] || len(update.RemovedResources) != 0 {
		t.Fatalf("Delta ADS(only subscribed endpoint changed) = %v, want current backend/orders", update)
	}

	// 即使 nonce 过期，订阅增减仍必须生效，回调不能把它当成非法请求拦截。
	sendTestDelta(t, stream, &discoveryv3.DeltaDiscoveryRequest{
		TypeUrl:                  resourcev3.EndpointType,
		ResponseNonce:            "stale",
		ResourceNamesSubscribe:   []string{"backend/operations"},
		ResourceNamesUnsubscribe: []string{"backend/orders"},
	})
	switched := receiveTestDelta(t, stream)
	if len(switched.Resources) != 1 || switched.Resources[0].Name != "backend/operations" || len(switched.RemovedResources) != 0 {
		t.Errorf("Delta ADS(switched subscription) = %v, want only operations, not an orders deletion", switched)
	}

	sendTestDelta(t, stream, &discoveryv3.DeltaDiscoveryRequest{TypeUrl: resourcev3.EndpointType, ResponseNonce: switched.Nonce})
	config.Backends[0].Endpoints[0].Address = "192.0.2.12"
	publishTestSnapshot(t, publisher, config)
	config.Backends[1].Endpoints[0].Address = "192.0.2.13"
	current := publishTestSnapshot(t, publisher, config)

	afterUnsubscribe := receiveTestDelta(t, stream)
	if len(afterUnsubscribe.Resources) != 1 || afterUnsubscribe.Resources[0].Name != "backend/operations" ||
		afterUnsubscribe.Resources[0].Version != current.GetVersionMap(resourcev3.EndpointType)["backend/operations"] {
		t.Errorf("Delta ADS(after orders unsubscribe) = %v, want only the new operations version", afterUnsubscribe)
	}
}

func TestDeltaADSReconnectSkipsKnownResources(t *testing.T) {
	publisher := NewPublisher("", "", nil)
	initial := publishTestSnapshot(t, publisher, twoPortConfig())
	client := newTestADSClient(t, publisher, logr.Discard())
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	stream, err := client.DeltaAggregatedResources(ctx)
	if err != nil {
		t.Fatalf("DeltaAggregatedResources(known versions) error = %v", err)
	}

	sendTestDelta(t, stream, &discoveryv3.DeltaDiscoveryRequest{
		Node:                    &corev3.Node{Id: "resumed-envoy", Cluster: sharedDataPlaneCluster},
		TypeUrl:                 resourcev3.RouteType,
		ResourceNamesSubscribe:  []string{"*"},
		InitialResourceVersions: initial.GetVersionMap(resourcev3.RouteType),
	})
	response := receiveTestDelta(t, stream)
	if len(response.Resources) != 0 || len(response.RemovedResources) != 0 {
		t.Errorf("Delta ADS(all versions known) = %v, want empty initial response without resending either RDS", response)
	}
}

func TestDeltaADSEmptySnapshotAndSotWDisabled(t *testing.T) {
	publisher := NewPublisher("", "", nil)
	publishTestSnapshot(t, publisher, dataplane.Config{})
	client := newTestADSClient(t, publisher, logr.Discard())
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	stream, err := client.DeltaAggregatedResources(ctx)
	if err != nil {
		t.Fatalf("DeltaAggregatedResources(empty) error = %v", err)
	}

	sendTestDelta(t, stream, &discoveryv3.DeltaDiscoveryRequest{
		Node:                   &corev3.Node{Id: "delta-envoy", Cluster: sharedDataPlaneCluster},
		TypeUrl:                resourcev3.ListenerType,
		ResourceNamesSubscribe: []string{"*"},
	})
	empty := receiveTestDelta(t, stream)
	if len(empty.Resources) != 0 || len(empty.RemovedResources) != 0 {
		t.Errorf("Delta ADS(empty snapshot) = %v, want empty initial response", empty)
	}

	legacy, err := client.StreamAggregatedResources(ctx)
	if err != nil {
		t.Fatalf("StreamAggregatedResources(disabled) open error = %v", err)
	}

	if _, err := legacy.Recv(); status.Code(err) != codes.Unimplemented {
		t.Errorf("StreamAggregatedResources(disabled) error = %v, want Unimplemented", err)
	}
}

func sendTestDelta(
	t *testing.T,
	stream discoveryv3.AggregatedDiscoveryService_DeltaAggregatedResourcesClient,
	request *discoveryv3.DeltaDiscoveryRequest,
) {
	t.Helper()
	if err := stream.Send(request); err != nil {
		t.Fatalf("Delta ADS Send(%s) error = %v", request.TypeUrl, err)
	}
}

func receiveTestDelta(
	t *testing.T,
	stream discoveryv3.AggregatedDiscoveryService_DeltaAggregatedResourcesClient,
) *discoveryv3.DeltaDiscoveryResponse {
	t.Helper()
	response, err := stream.Recv()
	if err != nil {
		t.Fatalf("Delta ADS Recv() error = %v", err)
	}

	if response.TypeUrl == "" || response.Nonce == "" {
		t.Fatalf("Delta ADS Recv() type/nonce = %q/%q, want nonempty", response.TypeUrl, response.Nonce)
	}

	return response
}

// twoPortConfig 为分发测试提供两个独立 RDS/EDS 资源，不依赖 Envoy 转换器的私有结构。
func twoPortConfig() dataplane.Config {
	config := dataplane.Config{
		Backends: []dataplane.Backend{
			{Name: "orders", Endpoints: []dataplane.Endpoint{{Address: "192.0.2.1", Port: 9000, Weight: 1}}},
			{Name: "operations", Endpoints: []dataplane.Endpoint{{Address: "192.0.2.2", Port: 9000, Weight: 1}}},
		},
	}
	for i, port := range []int32{8080, 9090} {
		backend := config.Backends[i].Name
		config.Listeners = append(config.Listeners, dataplane.Listener{
			Port: port,
			Hosts: []dataplane.Host{{
				Name: "gateway/" + backend,
				Routes: []dataplane.Route{{
					Name: backend, Path: "/orders", PathType: dataplane.PathMatchPrefix, BackendName: backend,
				}},
			}},
		})
	}

	return config
}

func publishTestSnapshot(t *testing.T, publisher *Publisher, config dataplane.Config) cachev3.ResourceSnapshot {
	t.Helper()
	if httpErr, aiErr := publisher.PublishTopology(t.Context(), config, nil, nil); httpErr != nil || aiErr != nil {
		t.Fatalf("PublishTopology(configuration) errors = %v / %v", httpErr, aiErr)
	}

	cache, ok := publisher.envoy.DiscoveryCache().(cachev3.SnapshotCache)
	if !ok {
		t.Fatal("Envoy DiscoveryCache() is not a SnapshotCache")
	}

	snapshot, err := cache.GetSnapshot(sharedDataPlaneCluster)
	if err != nil {
		t.Fatalf("GetSnapshot() error = %v", err)
	}

	return snapshot
}
