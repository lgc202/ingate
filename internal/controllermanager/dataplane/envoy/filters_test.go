package envoy

import (
	"slices"
	"strings"
	"testing"
	"time"

	clusterv3 "github.com/envoyproxy/go-control-plane/envoy/config/cluster/v3"
	corev3 "github.com/envoyproxy/go-control-plane/envoy/config/core/v3"
	listenerv3 "github.com/envoyproxy/go-control-plane/envoy/config/listener/v3"
	routev3 "github.com/envoyproxy/go-control-plane/envoy/config/route/v3"
	ratelimitv3 "github.com/envoyproxy/go-control-plane/envoy/extensions/filters/http/ratelimit/v3"
	hcmv3 "github.com/envoyproxy/go-control-plane/envoy/extensions/filters/network/http_connection_manager/v3"
	earlymutationv3 "github.com/envoyproxy/go-control-plane/envoy/extensions/http/early_header_mutation/header_mutation/v3"
	upstreamhttpv3 "github.com/envoyproxy/go-control-plane/envoy/extensions/upstreams/http/v3"
	resourcev3 "github.com/envoyproxy/go-control-plane/pkg/resource/v3"

	"github.com/lgc202/ingate/internal/controllermanager/dataplane"
	"github.com/lgc202/ingate/internal/pkg/accesslog"
	"github.com/lgc202/ingate/pkg/apis/gateway"
)

func TestAccessLogEnabledOnlyOnPublicListener(t *testing.T) {
	const socket = "/run/ingate/als.sock"
	publisher := NewPublisher("/run/ingate/ingress.sock", "/run/ingate/egress.sock", WithAccessLogSocket(socket))
	ai := aiFixture(t)
	host := ai.Listeners[0].Hosts[0]
	config := dataplane.Config{Listeners: []dataplane.Listener{{
		Port: 8080, Hosts: []dataplane.Host{{Name: host.Name, Hostname: "gateway.example.com"}},
	}}}

	if err := publisher.Publish(t.Context(), config); err != nil {
		t.Fatal(err)
	}

	if err := publisher.PublishAI(t.Context(), ai); err != nil {
		t.Fatal(err)
	}

	public := getTestResource(t, publisher, resourcev3.ListenerType, "listener/8080").(*listenerv3.Listener)
	internal := getTestResource(t, publisher, resourcev3.ListenerType, aiEgressName).(*listenerv3.Listener)
	publicHCM, internalHCM := new(hcmv3.HttpConnectionManager), new(hcmv3.HttpConnectionManager)
	if err := public.FilterChains[0].Filters[0].GetTypedConfig().UnmarshalTo(publicHCM); err != nil {
		t.Fatal(err)
	}

	if err := internal.FilterChains[0].Filters[0].GetTypedConfig().UnmarshalTo(internalHCM); err != nil {
		t.Fatal(err)
	}

	if len(publicHCM.AccessLog) != 1 || !publicHCM.GetAlwaysSetRequestIdInResponse() || len(publicHCM.EarlyHeaderMutationExtensions) != 1 {
		t.Fatalf("public listener did not enable ALS and canonical request IDs: %v", publicHCM)
	}

	mutation := new(earlymutationv3.HeaderMutation)
	if err := publicHCM.EarlyHeaderMutationExtensions[0].GetTypedConfig().UnmarshalTo(mutation); err != nil {
		t.Fatal(err)
	}

	if len(mutation.Mutations) != 1 || mutation.Mutations[0].GetRemove() != "x-request-id" || !publicHCM.GetGenerateRequestId().GetValue() {
		t.Errorf("public listener must remove caller request ID and enable generation: %v", publicHCM)
	}

	if len(internalHCM.AccessLog) != 0 {
		t.Error("internal egress would report a second Envoy access log")
	}

	routes := getTestResource(t, publisher, resourcev3.RouteType, "route/8080").(*routev3.RouteConfiguration).VirtualHosts[0].Routes
	hasStartTime := func(headers []*corev3.HeaderValueOption) bool {
		return slices.ContainsFunc(headers, func(header *corev3.HeaderValueOption) bool {
			return header.GetHeader().GetKey() == accesslog.StartTimeHeader &&
				header.GetHeader().GetValue() == "%START_TIME%" &&
				header.GetAppendAction() == corev3.HeaderValueOption_OVERWRITE_IF_EXISTS_OR_ADD
		})
	}
	for _, route := range routes[:2] {
		if !hasStartTime(route.GetRequestHeadersToAdd()) {
			t.Errorf("model route %q does not replace the client-supplied log time", route.GetName())
		}
	}

	if hasStartTime(routes[2].GetRequestHeadersToAdd()) {
		t.Errorf("model list route %q should not inject access log start time", routes[2].GetName())
	}

	if len(routes) <= 3 {
		t.Fatal("expected at least one MCP route in AI fixture")
	}

	for _, route := range routes[3:] {
		if !hasStartTime(route.GetRequestHeadersToAdd()) {
			t.Errorf("MCP route %q does not replace the client-supplied log time", route.GetName())
		}
	}

	snapshot, err := publisher.cache.GetSnapshot(sharedDataPlaneCluster)
	if err != nil {
		t.Fatal(err)
	}

	if snapshot.GetResources(resourcev3.ClusterType)[accessLogCluster] == nil {
		t.Error("public listener has no ALS destination cluster")
	}
}

const testPolicySocket = "/run/ingate/policy-rls.sock"

func TestPolicyRLSResources(t *testing.T) {
	publisher := NewPublisher("/run/ingate/ingress.sock", "/run/ingate/egress.sock", WithPolicyRLSSocket(testPolicySocket))
	ai := aiFixture(t)
	if err := publisher.PublishAI(t.Context(), ai); err != nil {
		t.Fatalf("PublishAI(fixture) error = %v, want nil", err)
	}

	config := twoPortConfig()
	public := &config.Listeners[0].Hosts[0]
	public.Name = ai.Listeners[0].Hosts[0].Name
	public.Routes[0].RateLimit = testRouteRateLimit("")
	public.Routes = append(public.Routes, dataplane.Route{
		Name: "unlimited", Path: "/unlimited", PathType: dataplane.PathMatchExact, BackendName: "orders",
	})
	secure := &config.Listeners[1].Hosts[0]
	secure.Hostname = "in.example.test"
	secure.TLS = &dataplane.ListenerTLSSettings{Name: "dev/test-cert"}
	secure.Routes[0].RateLimit = testRouteRateLimit(gateway.RateLimitFailureModeFailClosed)

	snapshot := publishTestSnapshot(t, publisher, config)
	listeners := snapshot.GetResources(resourcev3.ListenerType)
	if len(listeners) != 3 {
		t.Fatalf("rate limit snapshot has %d listeners, want HTTP, HTTPS and internal egress", len(listeners))
	}

	for name, resource := range listeners {
		listener := resource.(*listenerv3.Listener)
		if err := listener.ValidateAll(); err != nil {
			t.Errorf("Listener.ValidateAll(%q) error = %v, want nil", name, err)
		}

		for _, chain := range listener.FilterChains {
			hcm := new(hcmv3.HttpConnectionManager)
			if err := chain.Filters[0].GetTypedConfig().UnmarshalTo(hcm); err != nil {
				t.Fatalf("decode listener %q HCM: %v", name, err)
			}

			if name == aiEgressName {
				if filters := hcm.GetHttpFilters(); len(filters) != 1 || filters[0].GetName() != routerFilterName {
					t.Errorf("AI egress filters = %v, want only router", filters)
				}

				continue
			}

			assertPolicyRateLimitFilters(t, name, hcm.GetHttpFilters())
		}
	}

	cluster := snapshot.GetResources(resourcev3.ClusterType)[policyRLSCluster].(*clusterv3.Cluster)
	if err := cluster.ValidateAll(); err != nil {
		t.Errorf("Cluster.ValidateAll(ingate_policy_rls) error = %v, want nil", err)
	}

	pipe := cluster.GetLoadAssignment().GetEndpoints()[0].GetLbEndpoints()[0].GetEndpoint().GetAddress().GetPipe()
	if cluster.GetType() != clusterv3.Cluster_STATIC || pipe.GetPath() != testPolicySocket || cluster.GetConnectTimeout().AsDuration() != time.Second {
		t.Errorf("policy RLS cluster = %v, want static Unix socket %q with 1s connect timeout", cluster, testPolicySocket)
	}

	protocol := new(upstreamhttpv3.HttpProtocolOptions)
	err := cluster.GetTypedExtensionProtocolOptions()["envoy.extensions.upstreams.http.v3.HttpProtocolOptions"].UnmarshalTo(protocol)
	if err != nil || protocol.GetExplicitHttpConfig().GetHttp2ProtocolOptions() == nil {
		t.Errorf("policy RLS cluster protocol = (%v, %v), want explicit HTTP/2", protocol, err)
	}

	for name, resource := range snapshot.GetResources(resourcev3.RouteType) {
		routes := resource.(*routev3.RouteConfiguration)
		if err := routes.ValidateAll(); err != nil {
			t.Errorf("RouteConfiguration.ValidateAll(%q) error = %v, want nil", name, err)
		}

		for _, host := range routes.GetVirtualHosts() {
			for _, route := range host.GetRoutes() {
				limits := route.GetRoute().GetRateLimits()
				switch route.GetName() {
				case "orders":
					assertRouteRateLimitStage(t, route.GetName(), limits, 0)
				case "operations":
					assertRouteRateLimitStage(t, route.GetName(), limits, 1)
				default:
					if len(limits) != 0 {
						t.Errorf("route %q limits = %v, want none", route.GetName(), limits)
					}
				}
			}
		}
	}
}

func TestPolicyRLSDisabledRejectsLimitedRoute(t *testing.T) {
	publisher := NewPublisher("", "")
	config := twoPortConfig()
	snapshot := publishTestSnapshot(t, publisher, config)
	if snapshot.GetResources(resourcev3.ClusterType)[policyRLSCluster] != nil {
		t.Error("unconfigured policy RLS produced a cluster, want none")
	}

	config.Listeners[0].Hosts[0].Routes[0].RateLimit = testRouteRateLimit("")
	err := publisher.Publish(t.Context(), config)
	if err == nil || !strings.Contains(err.Error(), `HTTPRoute "team-a/orders" has spec.rateLimit but --policy-rls-socket is not configured`) {
		t.Errorf("Publish(limited route without socket) error = %v, want actionable route/flag error", err)
	}

	current, err := publisher.cache.GetSnapshot(sharedDataPlaneCluster)
	if err != nil || current != snapshot {
		t.Errorf("Publish(limited route without socket) changed the last successful snapshot, error = %v", err)
	}
}

func TestPolicyRLSUpdateRecompilesRoutesOnly(t *testing.T) {
	config := twoPortConfig()
	route := &config.Listeners[0].Hosts[0].Routes[0]
	route.RateLimit = testRouteRateLimit("")
	publisher := NewPublisher("", "", WithPolicyRLSSocket(testPolicySocket))
	first := publishTestSnapshot(t, publisher, config)

	route.RateLimit.Rules[0].Limit = 91
	next := publishTestSnapshot(t, publisher, config)
	limits := next.GetResources(resourcev3.RouteType)["route/8080"].(*routev3.RouteConfiguration).GetVirtualHosts()[0].GetRoutes()[0].GetRoute().GetRateLimits()
	assertRouteRateLimitStage(t, route.Name, limits, 0)

	if limits[0].GetActions()[6].GetGenericKey().GetDescriptorValue() != "91" {
		t.Errorf("updated descriptors = %v, want limit 91", limits)
	}

	previousRoute := first.GetResources(resourcev3.RouteType)["route/8080"].(*routev3.RouteConfiguration)
	oldLimit := previousRoute.GetVirtualHosts()[0].GetRoutes()[0].GetRoute().GetRateLimits()[0]
	if oldLimit.GetActions()[6].GetGenericKey().GetDescriptorValue() != "1000000000000" ||
		next.GetResources(resourcev3.ListenerType)["listener/8080"] != first.GetResources(resourcev3.ListenerType)["listener/8080"] ||
		next.GetResources(resourcev3.RouteType)["route/9090"] != first.GetResources(resourcev3.RouteType)["route/9090"] {
		t.Error("rate limit update mutated cached input or rebuilt unrelated resources")
	}
}

func assertPolicyRateLimitFilters(t *testing.T, listener string, filters []*hcmv3.HttpFilter) {
	t.Helper()

	if len(filters) != 3 || filters[2].GetName() != routerFilterName {
		t.Fatalf("listener %q filters = %v, want two rate limit filters followed by router", listener, filters)
	}

	for i, want := range []struct {
		name   string
		time   time.Duration
		status uint32
	}{
		{name: "ingate.filters.http.ratelimit.fail_open", time: 50 * time.Millisecond},
		{name: "ingate.filters.http.ratelimit.fail_closed", time: 100 * time.Millisecond, status: 503},
	} {
		config := new(ratelimitv3.RateLimit)
		if err := filters[i].GetTypedConfig().UnmarshalTo(config); err != nil {
			t.Fatalf("decode listener %q filter %q config: %v", listener, filters[i].GetName(), err)
		}

		service := config.GetRateLimitService()
		if filters[i].GetName() != want.name || config.GetStage() != uint32(i) || config.GetDomain() != "ingate" ||
			config.GetTimeout().AsDuration() != want.time || config.GetFailureModeDeny() != (want.status == 503) ||
			uint32(config.GetStatusOnError().GetCode()) != want.status || config.GetMetadataNamespace() != "ingate.ratelimit" ||
			service.GetTransportApiVersion() != corev3.ApiVersion_V3 || service.GetGrpcService().GetEnvoyGrpc().GetClusterName() != policyRLSCluster {
			t.Errorf("listener %q filter stage %d = %v, want %q with timeout %s, error status %d and ingate v3 RLS", listener, i, filters[i], want.name, want.time, want.status)
		}
	}
}

func assertRouteRateLimitStage(t *testing.T, route string, limits []*routev3.RateLimit, stage uint32) {
	t.Helper()

	if len(limits) != 2 {
		t.Fatalf("route %q has %d rate limits, want 2", route, len(limits))
	}

	for _, limit := range limits {
		if limit.GetStage().GetValue() != stage || len(limit.GetActions()) != 7 {
			t.Fatalf("route %q rate limit = %v, want stage %d and 7 actions", route, limit, stage)
		}
	}
}

func testRouteRateLimit(mode gateway.RateLimitFailureMode) *dataplane.RouteRateLimit {
	return &dataplane.RouteRateLimit{
		Namespace: "team-a", Name: "orders",
		RouteRateLimitConfig: gateway.RouteRateLimitConfig{FailureMode: mode, Rules: []gateway.RateLimitRule{
			{Name: "steady", Metric: gateway.RateLimitMetricRequests, Window: gateway.RateLimitWindowMinute, Limit: 1_000_000_000_000},
			{Name: "burst", Metric: gateway.RateLimitMetricRequests, Window: gateway.RateLimitWindowSecond, Limit: 5},
		}},
	}
}
