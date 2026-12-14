package envoy

import (
	stdcmp "cmp"
	"fmt"
	"slices"
	"strings"
	"testing"

	clusterv3 "github.com/envoyproxy/go-control-plane/envoy/config/cluster/v3"
	endpointv3 "github.com/envoyproxy/go-control-plane/envoy/config/endpoint/v3"
	listenerv3 "github.com/envoyproxy/go-control-plane/envoy/config/listener/v3"
	routev3 "github.com/envoyproxy/go-control-plane/envoy/config/route/v3"
	grpcaccesslogv3 "github.com/envoyproxy/go-control-plane/envoy/extensions/access_loggers/grpc/v3"
	ratelimitv3 "github.com/envoyproxy/go-control-plane/envoy/extensions/filters/http/ratelimit/v3"
	hcmv3 "github.com/envoyproxy/go-control-plane/envoy/extensions/filters/network/http_connection_manager/v3"
	tlsv3 "github.com/envoyproxy/go-control-plane/envoy/extensions/transport_sockets/tls/v3"
	cachetypes "github.com/envoyproxy/go-control-plane/pkg/cache/types"
	cachev3 "github.com/envoyproxy/go-control-plane/pkg/cache/v3"
	resourcev3 "github.com/envoyproxy/go-control-plane/pkg/resource/v3"
	"github.com/google/go-cmp/cmp"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/testing/protocmp"

	"github.com/lgc202/ingate/internal/controllermanager/dataplane"
	"github.com/lgc202/ingate/internal/pkg/aidataplane"
)

// resourceSet 保存参考测试构造的资源集合。
type resourceSet struct {
	listeners []*listenerv3.Listener
	routes    []*routev3.RouteConfiguration
	clusters  []*clusterv3.Cluster
	endpoints []*endpointv3.ClusterLoadAssignment
	secrets   []*tlsv3.Secret
}

func TestPublishReusesNamedResources(t *testing.T) {
	config := twoPortConfig()
	publisher := NewPublisher("", "")
	first := publishTestSnapshot(t, publisher, config)
	initialRoute := proto.Clone(first.GetResources(resourcev3.RouteType)["route/8080"])
	for _, typeURL := range []resourcev3.Type{
		resourcev3.ListenerType, resourcev3.RouteType, resourcev3.ClusterType, resourcev3.EndpointType,
	} {
		for name, resource := range first.GetResources(typeURL) {
			encoded, err := cachev3.MarshalResource(resource)
			if err != nil {
				t.Fatalf("MarshalResource(%s/%s) error = %v", typeURL, name, err)
			}

			if got, want := first.GetVersionMap(typeURL)[name], cachev3.HashResource(encoded); got != want {
				t.Errorf("initial resource version(%s/%s) = %q, want native hash %q", typeURL, name, got, want)
			}
		}
	}

	config.Listeners[0].Hosts[0].Routes[0].Path = "/v2/orders"
	changedRoute := publishTestSnapshot(t, publisher, config)

	assertNamedResourceChanges(t, first, changedRoute, resourcev3.RouteType, "route/8080")
	if diff := cmp.Diff(initialRoute, first.GetResources(resourcev3.RouteType)["route/8080"], protocmp.Transform()); diff != "" {
		t.Errorf("Publish(route update) modified previous snapshot (-want +got):\n%s", diff)
	}

	config.Backends[0].Endpoints[0].Address = "192.0.2.3"
	changedEndpoint := publishTestSnapshot(t, publisher, config)

	assertNamedResourceChanges(t, changedRoute, changedEndpoint, resourcev3.EndpointType, "backend/orders")

	config.Listeners = config.Listeners[1:]
	config.Backends = config.Backends[1:]
	afterDeletion := publishTestSnapshot(t, publisher, config)

	for typeURL, removed := range map[resourcev3.Type]string{
		resourcev3.ListenerType: "listener/8080", resourcev3.RouteType: "route/8080",
		resourcev3.ClusterType: "backend/orders", resourcev3.EndpointType: "backend/orders",
	} {
		if _, exists := afterDeletion.GetResources(typeURL)[removed]; exists {
			t.Errorf("Publish(deletion) retained resource %s/%s", typeURL, removed)
		}

		if _, exists := afterDeletion.GetVersionMap(typeURL)[removed]; exists {
			t.Errorf("Publish(deletion) retained version %s/%s", typeURL, removed)
		}

		if _, exists := changedEndpoint.GetResources(typeURL)[removed]; !exists {
			t.Errorf("Publish(deletion) modified previous snapshot %s/%s", typeURL, removed)
		}

		if changedEndpoint.GetVersionMap(typeURL)[removed] == "" {
			t.Errorf("Publish(deletion) removed previous snapshot version %s/%s", typeURL, removed)
		}

		for name, resource := range afterDeletion.GetResources(typeURL) {
			if resource != changedEndpoint.GetResources(typeURL)[name] {
				t.Errorf("Publish(deletion) replaced unrelated resource %s/%s", typeURL, name)
			}
		}
	}
}

func TestSnapshotResourceOrderDoesNotChangeVersions(t *testing.T) {
	config := twoPortConfig()
	publisher := NewPublisher("", "")
	first := publishTestSnapshot(t, publisher, config)

	slices.Reverse(config.Listeners)
	slices.Reverse(config.Backends)
	reordered := publishTestSnapshot(t, publisher, config)

	if reordered != first {
		t.Error("Publish(reordered independent resources) replaced unchanged snapshot")
	}
}

func TestSnapshotPreservesRoutePriority(t *testing.T) {
	config := twoPortConfig()
	host := &config.Listeners[0].Hosts[0]
	other := host.Routes[0]
	other.Name = "second"
	other.BackendName = "operations"
	host.Routes = append(host.Routes, other)
	publisher := NewPublisher("", "")
	first := publishTestSnapshot(t, publisher, config)

	// 相同路径条件依赖原列表顺序；不得像独立 RDS 资源一样按名称排序。
	slices.Reverse(host.Routes)
	reordered := publishTestSnapshot(t, publisher, config)

	assertNamedResourceChanges(t, first, reordered, resourcev3.RouteType, "route/8080")
}

func TestNewSnapshotRejectsDuplicateResourceNames(t *testing.T) {
	for _, typeURL := range []resourcev3.Type{
		resourcev3.ListenerType, resourcev3.RouteType, resourcev3.ClusterType, resourcev3.EndpointType,
	} {
		t.Run(typeURL, func(t *testing.T) {
			resources, err := buildResources(twoPortConfig())
			if err != nil {
				t.Fatalf("buildResources(two ports) error = %v", err)
			}

			switch typeURL {
			case resourcev3.ListenerType:
				resources.listeners = append(resources.listeners, resources.listeners[0])
			case resourcev3.RouteType:
				resources.routes = append(resources.routes, resources.routes[0])
			case resourcev3.ClusterType:
				resources.clusters = append(resources.clusters, resources.clusters[0])
			case resourcev3.EndpointType:
				resources.endpoints = append(resources.endpoints, resources.endpoints[0])
			}

			if _, err := newSnapshot(resources); err == nil {
				t.Errorf("newSnapshot(duplicate %s name) error = nil, want duplicate rejected", typeURL)
			}
		})
	}
}

func TestResourceVersionDependsOnNamedVersions(t *testing.T) {
	first := map[string]string{"route/8080": "a", "route/9090": "b"}
	version := resourceVersion(first)

	if got := resourceVersion(map[string]string{"route/9090": "b", "route/8080": "a"}); got != version {
		t.Errorf("resourceVersion(reordered map) = %q, want %q", got, version)
	}

	for name, changed := range map[string]map[string]string{
		"content": {"route/8080": "changed", "route/9090": "b"},
		"rename":  {"route/8181": "a", "route/9090": "b"},
		"delete":  {"route/8080": "a"},
	} {
		if got := resourceVersion(changed); got == version {
			t.Errorf("resourceVersion(%s) = %q, want different from %q", name, got, version)
		}
	}

	if resourceVersion(map[string]string{"a": "bc"}) == resourceVersion(map[string]string{"ab": "c"}) {
		t.Error("resourceVersion(ambiguous concatenation) collided, want length-delimited names and versions")
	}
}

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
	if err := publisher.Publish(t.Context(), config); err != nil {
		t.Fatalf("Publish(configuration) error = %v", err)
	}

	snapshot, err := publisher.cache.GetSnapshot(sharedDataPlaneCluster)
	if err != nil {
		t.Fatalf("GetSnapshot() error = %v", err)
	}

	if err := validateSnapshot(snapshot.(*cachev3.Snapshot)); err != nil {
		t.Fatalf("validate published snapshot: %v", err)
	}

	return snapshot
}

func assertNamedResourceChanges(
	t *testing.T,
	previous, next cachev3.ResourceSnapshot,
	changedType resourcev3.Type,
	changedName string,
) {
	t.Helper()
	for _, typeURL := range []resourcev3.Type{
		resourcev3.ListenerType, resourcev3.RouteType, resourcev3.ClusterType, resourcev3.EndpointType,
	} {
		before := previous.GetResources(typeURL)
		after := next.GetResources(typeURL)
		if len(after) != len(before) {
			t.Errorf("resource count(%s) = %d, want unchanged %d", typeURL, len(after), len(before))
		}

		for name, resource := range before {
			nextResource, exists := after[name]
			if !exists {
				t.Errorf("resource %s/%s disappeared during content update", typeURL, name)
				continue
			}

			changed := typeURL == changedType && name == changedName
			sameResource := resource == nextResource
			sameVersion := previous.GetVersionMap(typeURL)[name] == next.GetVersionMap(typeURL)[name]
			if sameResource == changed || sameVersion == changed {
				t.Errorf("resource %s/%s reused/version equal = %t/%t, want changed = %t", typeURL, name, sameResource, sameVersion, changed)
			}
		}
	}
}

func getTestResource(t *testing.T, publisher *Publisher, typeURL, name string) cachetypes.Resource {
	t.Helper()

	snapshot, err := publisher.cache.GetSnapshot(sharedDataPlaneCluster)
	if err != nil {
		t.Fatalf("get Envoy snapshot: %v", err)
	}

	return snapshot.GetResources(typeURL)[name]
}

func TestPublishBackendUpdatesCDSAndEDSWithoutChangingRoutes(t *testing.T) {
	publisher := NewPublisher("", "", WithSystemCABundle("/run/ingate/ca.pem"))
	config := twoPortConfig()
	before := publishTestSnapshot(t, publisher, config)
	backend := ownBackend(config.Backends[0])
	backend.Endpoints[0].Address = "192.0.2.18"
	if err := publisher.PublishBackend(t.Context(), backend); err != nil {
		t.Fatalf("publish IP-only update: %v", err)
	}

	afterIP, err := publisher.cache.GetSnapshot(sharedDataPlaneCluster)
	if err != nil {
		t.Fatalf("get snapshot after IP update: %v", err)
	}

	name := clusterName(backend.Name)
	if afterIP.GetResources(resourcev3.EndpointType)[name] == before.GetResources(resourcev3.EndpointType)[name] ||
		afterIP.GetResources(resourcev3.ClusterType)[name] != before.GetResources(resourcev3.ClusterType)[name] {
		t.Error("IP-only edit must change its EDS assignment and retain CDS")
	}

	backend.TLS = &dataplane.BackendTLSSettings{SNI: "upstream.example"}
	if err := publisher.PublishBackend(t.Context(), backend); err != nil {
		t.Fatalf("publish TLS-only update: %v", err)
	}

	afterTLS, err := publisher.cache.GetSnapshot(sharedDataPlaneCluster)
	if err != nil {
		t.Fatalf("get snapshot after TLS update: %v", err)
	}

	if afterTLS.GetResources(resourcev3.ClusterType)[name] == afterIP.GetResources(resourcev3.ClusterType)[name] ||
		afterTLS.GetResources(resourcev3.EndpointType)[name] != afterIP.GetResources(resourcev3.EndpointType)[name] {
		t.Error("TLS-only edit must change its CDS cluster and retain EDS")
	}

	for _, typeURL := range []string{resourcev3.ListenerType, resourcev3.RouteType} {
		for name, previous := range before.GetResources(typeURL) {
			if afterTLS.GetResources(typeURL)[name] != previous || afterIP.GetResources(typeURL)[name] != previous {
				t.Errorf("Backend content edit rebuilt %s %q", typeURL, name)
			}
		}
	}

	cluster := afterTLS.GetResources(resourcev3.ClusterType)[name].(*clusterv3.Cluster)
	var tls tlsv3.UpstreamTlsContext
	if err := cluster.GetTransportSocket().GetTypedConfig().UnmarshalTo(&tls); err != nil {
		t.Fatalf("decode updated TLS context: %v", err)
	}

	if got := tls.GetCommonTlsContext().GetValidationContext().GetTrustedCa().GetFilename(); got != "/run/ingate/ca.pem" {
		t.Errorf("updated TLS trust path = %q, want /run/ingate/ca.pem", got)
	}
}

// newSnapshot 使用原生完整构建路径生成测试参考快照。
func newSnapshot(resources resourceSet) (*cachev3.Snapshot, error) {
	groups := []struct {
		typeURL resourcev3.Type
		items   []cachetypes.Resource
	}{
		{typeURL: resourcev3.ClusterType, items: make([]cachetypes.Resource, 0, len(resources.clusters))},
		{typeURL: resourcev3.EndpointType, items: make([]cachetypes.Resource, 0, len(resources.endpoints))},
		{typeURL: resourcev3.ListenerType, items: make([]cachetypes.Resource, 0, len(resources.listeners))},
		{typeURL: resourcev3.RouteType, items: make([]cachetypes.Resource, 0, len(resources.routes))},
		{typeURL: resourcev3.SecretType, items: make([]cachetypes.Resource, 0, len(resources.secrets))},
	}
	for _, resource := range resources.clusters {
		groups[0].items = append(groups[0].items, resource)
	}

	for _, resource := range resources.endpoints {
		groups[1].items = append(groups[1].items, resource)
	}

	for _, resource := range resources.listeners {
		groups[2].items = append(groups[2].items, resource)
	}

	for _, resource := range resources.routes {
		groups[3].items = append(groups[3].items, resource)
	}

	for _, resource := range resources.secrets {
		groups[4].items = append(groups[4].items, resource)
	}

	snapshot := &cachev3.Snapshot{}
	for _, group := range groups {
		// 只规范化独立资源的排列，不调整 VirtualHost、Route 等有优先级的列表。
		slices.SortFunc(group.items, func(a, b cachetypes.Resource) int {
			return stdcmp.Compare(cachev3.GetResourceName(a), cachev3.GetResourceName(b))
		})
		for i := 1; i < len(group.items); i++ {
			name := cachev3.GetResourceName(group.items[i])
			if name == cachev3.GetResourceName(group.items[i-1]) {
				return nil, fmt.Errorf("duplicate %s resource %q", group.typeURL, name)
			}
		}

		index := cachev3.GetResponseType(group.typeURL)
		snapshot.Resources[index] = cachev3.NewResources("", group.items)
	}

	// 复用 go-control-plane 的确定性序列化与内容哈希，不另定义资源版本协议。
	// 在 SetSnapshot 前构造，避免读者可见后再惰性写入版本表。
	if err := snapshot.ConstructVersionMap(); err != nil {
		return nil, fmt.Errorf("version xDS resources: %w", err)
	}

	for _, group := range groups {
		index := cachev3.GetResponseType(group.typeURL)
		snapshot.Resources[index].Version = resourceVersion(snapshot.GetVersionMap(group.typeURL))
	}

	if err := validateSnapshot(snapshot); err != nil {
		return nil, err
	}

	return snapshot, nil
}

func TestSnapshotValidationRejectsMissingListenerServiceClusters(t *testing.T) {
	for _, tt := range []struct {
		name string
		kind resourceKind
	}{
		{name: accessLogCluster, kind: alsCluster},
		{name: policyRLSCluster, kind: rlsCluster},
	} {
		t.Run(tt.name, func(t *testing.T) {
			publisher := NewPublisher("", "",
				WithAccessLogSocket("/run/ingate/als.sock"), WithPolicyRLSSocket("/run/ingate/policy.sock"),
			)
			before := publishTestSnapshot(t, publisher, twoPortConfig())

			_, err := publisher.apply(t.Context(), true, func(desired map[resourceKey]resourceIR) error {
				delete(desired, resourceKey{kind: tt.kind})

				return nil
			})
			if err != nil {
				t.Fatalf("remove %s: %v", tt.name, err)
			}

			after, err := publisher.cache.GetSnapshot(sharedDataPlaneCluster)
			if err != nil || after == before {
				t.Fatalf("snapshot after removing cluster = %p, %v, want a new snapshot", after, err)
			}

			if err := validateSnapshot(after.(*cachev3.Snapshot)); err == nil || !strings.Contains(err.Error(), tt.name) {
				t.Errorf("validate snapshot without %s: %v, want missing cluster error", tt.name, err)
			}
		})
	}
}

func validateSnapshot(snapshot *cachev3.Snapshot) error {
	if err := snapshot.Consistent(); err != nil {
		return fmt.Errorf("check xDS references: %w", err)
	}

	for _, group := range snapshot.Resources {
		for name, item := range group.Items {
			resource := item.Resource.(interface{ ValidateAll() error })
			if err := resource.ValidateAll(); err != nil {
				return fmt.Errorf("validate xDS resource %q: %w", name, err)
			}
		}
	}

	return checkClusterReferences(snapshot)
}

func checkClusterReferences(snapshot *cachev3.Snapshot) error {
	clusters := snapshot.Resources[cachetypes.Cluster].Items
	for _, item := range snapshot.Resources[cachetypes.Route].Items {
		routeConfig := item.Resource.(*routev3.RouteConfiguration)
		for _, host := range routeConfig.VirtualHosts {
			for _, route := range host.Routes {
				// 直返动作不引用 Cluster；只校验转发动作的后端。
				if route.GetRoute() == nil {
					continue
				}

				name := route.GetRoute().GetCluster()
				if _, found := clusters[name]; !found {
					return fmt.Errorf("route %q references missing cluster %q", route.Name, name)
				}
			}
		}
	}

	for _, item := range snapshot.Resources[cachetypes.Listener].Items {
		listener := item.Resource.(*listenerv3.Listener)
		chains := append(slices.Clone(listener.FilterChains), listener.DefaultFilterChain)
		for _, chain := range chains {
			for _, filter := range chain.GetFilters() {
				if filter.Name != hcmFilterName {
					continue
				}

				if err := checkHCMClusterReferences(filter, clusters); err != nil {
					return fmt.Errorf("listener %q: %w", listener.Name, err)
				}
			}
		}
	}

	return nil
}

func checkHCMClusterReferences(filter *listenerv3.Filter, clusters map[string]cachetypes.ResourceWithTTL) error {
	hcm := &hcmv3.HttpConnectionManager{}
	if err := filter.GetTypedConfig().UnmarshalTo(hcm); err != nil {
		return fmt.Errorf("decode HTTP connection manager: %w", err)
	}

	if err := hcm.ValidateAll(); err != nil {
		return fmt.Errorf("validate HTTP connection manager: %w", err)
	}

	for _, logger := range hcm.AccessLog {
		config := &grpcaccesslogv3.HttpGrpcAccessLogConfig{}
		if !logger.GetTypedConfig().MessageIs(config) {
			continue
		}

		if err := logger.GetTypedConfig().UnmarshalTo(config); err != nil {
			return fmt.Errorf("decode HTTP access logger: %w", err)
		}

		name := config.GetCommonConfig().GetGrpcService().GetEnvoyGrpc().GetClusterName()
		if _, found := clusters[name]; name != "" && !found {
			return fmt.Errorf("access logger references missing cluster %q", name)
		}
	}

	for _, filter := range hcm.HttpFilters {
		config := &ratelimitv3.RateLimit{}
		if !filter.GetTypedConfig().MessageIs(config) {
			continue
		}

		if err := filter.GetTypedConfig().UnmarshalTo(config); err != nil {
			return fmt.Errorf("decode rate limit filter: %w", err)
		}

		if err := config.ValidateAll(); err != nil {
			return fmt.Errorf("validate rate limit filter: %w", err)
		}

		name := config.GetRateLimitService().GetGrpcService().GetEnvoyGrpc().GetClusterName()
		if _, found := clusters[name]; name != "" && !found {
			return fmt.Errorf("rate limit filter references missing cluster %q", name)
		}
	}

	return nil
}

func TestPublishRetainsTranslationAfterRejectedCandidate(t *testing.T) {
	config := twoPortConfig()
	publisher := NewPublisher("", "")
	first := publishTestSnapshot(t, publisher, config)
	previousRoute := getTestResource(t, publisher, resourcev3.RouteType, "route/8080")
	previousBackend := getTestResource(t, publisher, resourcev3.ClusterType, "backend/operations")

	// 同批修改两份 RDS，其中一份无法转换时应保留旧快照。
	config.Listeners[0].Hosts[0].Routes[0].Path = "/changed"
	config.Listeners[1].Hosts[0].Routes[0].PathType = "Unknown"

	if err := publisher.Publish(t.Context(), config); err == nil {
		t.Fatal("Publish(invalid route) error = nil, want candidate rejected")
	}

	if getTestResource(t, publisher, resourcev3.RouteType, "route/8080") != previousRoute || getTestResource(t, publisher, resourcev3.ClusterType, "backend/operations") != previousBackend {
		t.Error("failed conversion partially replaced HTTP translation cache")
	}

	emptyAI := aidataplane.Config{
		FormatVersion:   aidataplane.FormatVersionV1,
		Listeners:       []aidataplane.Listener{},
		Backends:        []aidataplane.Backend{},
		NetworkBackends: []aidataplane.NetworkBackend{},
	}

	if err := publisher.PublishAI(t.Context(), emptyAI); err != nil {
		t.Fatalf("PublishAI(after rejected HTTP) error = %v, want original HTTP state usable", err)
	}

	current, err := publisher.cache.GetSnapshot(sharedDataPlaneCluster)
	if err != nil {
		t.Fatalf("GetSnapshot(after rejected candidates) error = %v", err)
	}

	if current != first {
		t.Error("rejected candidates changed the previous valid snapshot")
	}
}
