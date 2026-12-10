package gateway

import (
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/lgc202/ingate/internal/controllermanager/dataplane"
	gatewayapi "github.com/lgc202/ingate/pkg/apis/gateway"
	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
)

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
	route.Spec.RateLimit = &gatewayv1alpha1.RouteRateLimitConfig{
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
		RouteRateLimitConfig: gatewayapi.RouteRateLimitConfig{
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
