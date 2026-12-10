// Package envoy 把已接纳的共享数据面配置转换为 Envoy xDS 资源。
package envoy

import (
	"cmp"
	"fmt"
	"net"
	"net/netip"
	"slices"
	"strconv"
	"time"

	clusterv3 "github.com/envoyproxy/go-control-plane/envoy/config/cluster/v3"
	corev3 "github.com/envoyproxy/go-control-plane/envoy/config/core/v3"
	endpointv3 "github.com/envoyproxy/go-control-plane/envoy/config/endpoint/v3"
	listenerv3 "github.com/envoyproxy/go-control-plane/envoy/config/listener/v3"
	routev3 "github.com/envoyproxy/go-control-plane/envoy/config/route/v3"
	routerv3 "github.com/envoyproxy/go-control-plane/envoy/extensions/filters/http/router/v3"
	hcmv3 "github.com/envoyproxy/go-control-plane/envoy/extensions/filters/network/http_connection_manager/v3"
	upstreamhttpv3 "github.com/envoyproxy/go-control-plane/envoy/extensions/upstreams/http/v3"
	"google.golang.org/protobuf/types/known/anypb"
	"google.golang.org/protobuf/types/known/durationpb"
	"google.golang.org/protobuf/types/known/wrapperspb"

	"github.com/lgc202/ingate/internal/controllermanager/dataplane"
)

const (
	listenerAddress  = "0.0.0.0"
	hcmFilterName    = "envoy.filters.network.http_connection_manager"
	routerFilterName = "envoy.filters.http.router"
)

type publicHTTPOptions struct {
	accessLogEnabled bool
	rateLimitFilters []*hcmv3.HttpFilter
}

func newRouteConfiguration(listener dataplane.Listener) (*routev3.RouteConfiguration, error) {
	return newNamedRouteConfiguration(routeName(listener.Port), listener.Hosts)
}

func newNamedRouteConfiguration(name string, hosts []dataplane.Host) (*routev3.RouteConfiguration, error) {
	config := &routev3.RouteConfiguration{
		Name:                     name,
		IgnorePortInHostMatching: true,
	}
	for _, host := range hosts {
		virtualHost, err := newVirtualHost(host)
		if err != nil {
			return nil, err
		}

		config.VirtualHosts = append(config.VirtualHosts, virtualHost)
	}

	return config, nil
}

func newVirtualHost(host dataplane.Host) (*routev3.VirtualHost, error) {
	domain := host.Hostname
	if domain == "" {
		domain = "*"
	}

	virtualHost := &routev3.VirtualHost{Name: host.Name, Domains: []string{domain}}

	routes := slices.Clone(host.Routes)
	slices.SortStableFunc(routes, compareRoutes)
	for _, route := range routes {
		match, err := newRouteMatch(route)
		if err != nil {
			return nil, fmt.Errorf("route %q: %w", route.Name, err)
		}

		xdsRoute := &routev3.Route{
			Name:  route.Name,
			Match: match,
			Action: &routev3.Route_Route{Route: &routev3.RouteAction{
				ClusterSpecifier: &routev3.RouteAction_Cluster{Cluster: clusterName(route.BackendName)},
				RateLimits:       newRouteRateLimits(route.RateLimit),
			}},
		}
		if route.BackendName == "" {
			xdsRoute.Action = &routev3.Route_DirectResponse{DirectResponse: &routev3.DirectResponseAction{Status: 500}}
		}

		virtualHost.Routes = append(virtualHost.Routes, xdsRoute)
	}

	return virtualHost, nil
}

// Envoy 按数组顺序选择首个匹配项；平局保留 Controller 的跨资源和规则列表排序。
func compareRoutes(a, b dataplane.Route) int {
	if a.PathType != b.PathType {
		if a.PathType == dataplane.PathMatchExact {
			return -1
		}

		if b.PathType == dataplane.PathMatchExact {
			return 1
		}

		return cmp.Compare(a.PathType, b.PathType)
	}

	if a.PathType == dataplane.PathMatchPrefix && len(a.Path) != len(b.Path) {
		return cmp.Compare(len(b.Path), len(a.Path))
	}

	return 0
}

func newRouteMatch(route dataplane.Route) (*routev3.RouteMatch, error) {
	match := &routev3.RouteMatch{}

	switch route.PathType {
	case dataplane.PathMatchExact:
		match.PathSpecifier = &routev3.RouteMatch_Path{Path: route.Path}
	case dataplane.PathMatchPrefix:
		if route.Path == "/" {
			match.PathSpecifier = &routev3.RouteMatch_Prefix{Prefix: route.Path}
		} else {
			match.PathSpecifier = &routev3.RouteMatch_PathSeparatedPrefix{PathSeparatedPrefix: route.Path}
		}
	default:
		return nil, fmt.Errorf("unsupported path match type %q", route.PathType)
	}

	return match, nil
}

func newListener(port int32, options publicHTTPOptions) (*listenerv3.Listener, error) {
	filter, err := newHTTPFilter(port, routeName(port), options)
	if err != nil {
		return nil, err
	}

	listener := &listenerv3.Listener{
		Name:         "listener/" + strconv.FormatInt(int64(port), 10),
		Address:      socketAddress(listenerAddress, port),
		FilterChains: []*listenerv3.FilterChain{{Filters: []*listenerv3.Filter{filter}}},
	}

	return listener, nil
}

func newHTTPFilter(port int32, route string, options publicHTTPOptions) (*listenerv3.Filter, error) {
	routerConfig, err := anypb.New(&routerv3.Router{})
	if err != nil {
		return nil, fmt.Errorf("marshal router filter: %w", err)
	}

	hcm := &hcmv3.HttpConnectionManager{
		StatPrefix: "listener_" + strconv.FormatInt(int64(port), 10),
		RouteSpecifier: &hcmv3.HttpConnectionManager_Rds{Rds: &hcmv3.Rds{
			ConfigSource:    adsConfigSource(),
			RouteConfigName: route,
		}},
		HttpFilters: append(slices.Clone(options.rateLimitFilters), &hcmv3.HttpFilter{
			Name:       routerFilterName,
			ConfigType: &hcmv3.HttpFilter_TypedConfig{TypedConfig: routerConfig},
		}),
	}
	if options.accessLogEnabled {
		if err := configureAccessLog(hcm); err != nil {
			return nil, err
		}
	}

	hcmConfig, err := anypb.New(hcm)
	if err != nil {
		return nil, fmt.Errorf("marshal HTTP connection manager: %w", err)
	}

	return &listenerv3.Filter{
		Name:       hcmFilterName,
		ConfigType: &listenerv3.Filter_TypedConfig{TypedConfig: hcmConfig},
	}, nil
}

func newGRPCSocketCluster(name, socket string, timeout time.Duration) (*clusterv3.Cluster, error) {
	protocol, err := anypb.New(&upstreamhttpv3.HttpProtocolOptions{
		UpstreamProtocolOptions: &upstreamhttpv3.HttpProtocolOptions_ExplicitHttpConfig_{
			ExplicitHttpConfig: &upstreamhttpv3.HttpProtocolOptions_ExplicitHttpConfig{
				ProtocolConfig: &upstreamhttpv3.HttpProtocolOptions_ExplicitHttpConfig_Http2ProtocolOptions{
					Http2ProtocolOptions: &corev3.Http2ProtocolOptions{},
				},
			},
		},
	})
	if err != nil {
		return nil, fmt.Errorf("marshal upstream protocol for cluster %q: %w", name, err)
	}

	return newSocketCluster(name, socket, timeout, map[string]*anypb.Any{
		"envoy.extensions.upstreams.http.v3.HttpProtocolOptions": protocol,
	}), nil
}

func newSocketCluster(name, socket string, timeout time.Duration, options map[string]*anypb.Any) *clusterv3.Cluster {
	return &clusterv3.Cluster{
		Name:                          name,
		ClusterDiscoveryType:          &clusterv3.Cluster_Type{Type: clusterv3.Cluster_STATIC},
		ConnectTimeout:                durationpb.New(timeout),
		TypedExtensionProtocolOptions: options,
		LoadAssignment: &endpointv3.ClusterLoadAssignment{
			ClusterName: name,
			Endpoints: []*endpointv3.LocalityLbEndpoints{{LbEndpoints: []*endpointv3.LbEndpoint{{
				HostIdentifier: &endpointv3.LbEndpoint_Endpoint{Endpoint: &endpointv3.Endpoint{
					Address: &corev3.Address{Address: &corev3.Address_Pipe{Pipe: &corev3.Pipe{Path: socket}}},
				}},
			}}}},
		},
	}
}

func newCluster(backend dataplane.Backend, caBundle string) (*clusterv3.Cluster, *endpointv3.ClusterLoadAssignment, error) {
	name := clusterName(backend.Name)
	assignment, hasDNSName := newEndpointAssignment(name, backend.Endpoints)
	cluster := &clusterv3.Cluster{
		Name:           name,
		ConnectTimeout: durationpb.New(5 * time.Second),
		LbPolicy:       clusterv3.Cluster_ROUND_ROBIN,
	}
	if hasDNSName {
		// EDS 不负责普通 DNS 解析；含域名的后端交由 Envoy 的 DNS Cluster 解析。
		// Envoy 默认 AUTO 会优先选择 IPv6 并丢弃 IPv4，在无 IPv6 出口的容器环境中访问双栈域名会失败；
		// V4_PREFERRED 优先使用 IPv4，同时保留纯 IPv6 服务的回落能力。
		cluster.ClusterDiscoveryType = &clusterv3.Cluster_Type{Type: clusterv3.Cluster_STRICT_DNS}
		cluster.DnsLookupFamily = clusterv3.Cluster_V4_PREFERRED
		cluster.LoadAssignment = assignment
	} else {
		cluster.ClusterDiscoveryType = &clusterv3.Cluster_Type{Type: clusterv3.Cluster_EDS}
		cluster.EdsClusterConfig = &clusterv3.Cluster_EdsClusterConfig{
			EdsConfig:   adsConfigSource(),
			ServiceName: name,
		}
	}

	if backend.TLS != nil {
		socket, err := newUpstreamTLSSocket(*backend.TLS, caBundle)
		if err != nil {
			return nil, nil, fmt.Errorf("build TLS for cluster %q: %w", name, err)
		}

		cluster.TransportSocket = socket
	}

	return cluster, assignment, nil
}

// newEndpointAssignment 使用已排序的端点构建负载分配，并识别是否需要 DNS。
func newEndpointAssignment(name string, endpoints []dataplane.Endpoint) (*endpointv3.ClusterLoadAssignment, bool) {
	locality := &endpointv3.LocalityLbEndpoints{}
	hasDNSName := false
	for _, endpoint := range endpoints {
		if _, err := netip.ParseAddr(endpoint.Address); err != nil {
			hasDNSName = true
		}

		locality.LbEndpoints = append(locality.LbEndpoints, &endpointv3.LbEndpoint{
			HostIdentifier: &endpointv3.LbEndpoint_Endpoint{Endpoint: &endpointv3.Endpoint{
				Address:  socketAddress(endpoint.Address, endpoint.Port),
				Hostname: net.JoinHostPort(endpoint.Address, strconv.Itoa(int(endpoint.Port))),
			}},
			LoadBalancingWeight: wrapperspb.UInt32(uint32(endpoint.Weight)),
		})
	}

	return &endpointv3.ClusterLoadAssignment{
		ClusterName: name,
		Endpoints:   []*endpointv3.LocalityLbEndpoints{locality},
	}, hasDNSName
}

func adsConfigSource() *corev3.ConfigSource {
	return &corev3.ConfigSource{
		ConfigSourceSpecifier: &corev3.ConfigSource_Ads{Ads: &corev3.AggregatedConfigSource{}},
		ResourceApiVersion:    corev3.ApiVersion_V3,
	}
}

func socketAddress(address string, port int32) *corev3.Address {
	return &corev3.Address{
		Address: &corev3.Address_SocketAddress{
			SocketAddress: &corev3.SocketAddress{
				Address:       address,
				PortSpecifier: &corev3.SocketAddress_PortValue{PortValue: uint32(port)},
			},
		},
	}
}

func routeName(port int32) string {
	return "route/" + strconv.FormatInt(int64(port), 10)
}

func clusterName(backend string) string {
	return "backend/" + backend
}
