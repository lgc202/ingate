package compiler

import (
	"cmp"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"time"

	clusterv3 "github.com/envoyproxy/go-control-plane/envoy/config/cluster/v3"
	corev3 "github.com/envoyproxy/go-control-plane/envoy/config/core/v3"
	endpointv3 "github.com/envoyproxy/go-control-plane/envoy/config/endpoint/v3"
	routev3 "github.com/envoyproxy/go-control-plane/envoy/config/route/v3"
	tlsv3 "github.com/envoyproxy/go-control-plane/envoy/extensions/transport_sockets/tls/v3"
	upstreamhttpv3 "github.com/envoyproxy/go-control-plane/envoy/extensions/upstreams/http/v3"
	matcherv3 "github.com/envoyproxy/go-control-plane/envoy/type/matcher/v3"
	"google.golang.org/protobuf/types/known/anypb"
	"google.golang.org/protobuf/types/known/durationpb"
	"google.golang.org/protobuf/types/known/wrapperspb"

	"github.com/lgc202/ingate/internal/controlplane/resource"
)

const (
	defaultClusterMaxConnections = 1024
	defaultClusterMaxPending     = 1024
	defaultClusterMaxRequests    = 1024
	defaultClusterMaxRetries     = 3
	defaultLogicalDNSRefreshRate = 30 * time.Second
)

func newUpstreamCluster(u compiledUpstream, systemCABundle string) (*clusterv3.Cluster, *endpointv3.ClusterLoadAssignment, error) {
	cName := u.clusterName
	cla, dnsCount := newEndpointAssignment(cName, u.network.Endpoints)
	c := &clusterv3.Cluster{
		Name:           cName,
		ConnectTimeout: durationpb.New(5 * time.Second),
		LbPolicy:       clusterv3.Cluster_ROUND_ROBIN,
		CircuitBreakers: &clusterv3.CircuitBreakers{
			Thresholds: []*clusterv3.CircuitBreakers_Thresholds{{
				Priority:           corev3.RoutingPriority_DEFAULT,
				MaxConnections:     wrapperspb.UInt32(defaultClusterMaxConnections),
				MaxPendingRequests: wrapperspb.UInt32(defaultClusterMaxPending),
				MaxRequests:        wrapperspb.UInt32(defaultClusterMaxRequests),
				MaxRetries:         wrapperspb.UInt32(defaultClusterMaxRetries),
			}},
		},
	}

	switch {
	case dnsCount == 0:
		c.ClusterDiscoveryType = &clusterv3.Cluster_Type{Type: clusterv3.Cluster_EDS}
		c.EdsClusterConfig = &clusterv3.Cluster_EdsClusterConfig{
			EdsConfig:   adsConfigSource(),
			ServiceName: cName,
		}
	case len(u.network.Endpoints) == 1 && dnsCount == 1:
		// 单域名 SaaS / 公有云上游使用 LOGICAL_DNS + respect_dns_ttl，避免 GeoDNS/CDN 频繁断连抖动。
		c.ClusterDiscoveryType = &clusterv3.Cluster_Type{Type: clusterv3.Cluster_LOGICAL_DNS}
		c.DnsLookupFamily = clusterv3.Cluster_V4_PREFERRED
		c.RespectDnsTtl = true                                          //nolint:staticcheck // Envoy LOGICAL_DNS 标准字段，兼容全版本 Envoy v3。
		c.DnsRefreshRate = durationpb.New(defaultLogicalDNSRefreshRate) //nolint:staticcheck // Envoy LOGICAL_DNS 标准字段，兼容全版本 Envoy v3。
		c.LoadAssignment = cla
	default:
		c.ClusterDiscoveryType = &clusterv3.Cluster_Type{Type: clusterv3.Cluster_STRICT_DNS}
		c.DnsLookupFamily = clusterv3.Cluster_V4_PREFERRED
		c.LoadAssignment = cla
	}

	if u.network.TLS != nil {
		sni := u.network.EffectiveSNI()
		socket, err := newUpstreamTLSSocket(sni, u.caPEM, systemCABundle, u.network.TLS.InsecureSkipVerify)
		if err != nil {
			return nil, nil, fmt.Errorf("build TLS for cluster %q: %w", cName, err)
		}

		c.TransportSocket = socket

		// TLS 上游自动通过 ALPN 协商 HTTP/2 并兼容 HTTP/1.1。
		autoHTTP, err := anypb.New(&upstreamhttpv3.HttpProtocolOptions{
			UpstreamProtocolOptions: &upstreamhttpv3.HttpProtocolOptions_AutoConfig{
				AutoConfig: &upstreamhttpv3.HttpProtocolOptions_AutoHttpConfig{},
			},
		})
		if err != nil {
			return nil, nil, fmt.Errorf("marshal auto HTTP protocol options for %q: %w", cName, err)
		}

		c.TypedExtensionProtocolOptions = map[string]*anypb.Any{
			"envoy.extensions.upstreams.http.v3.HttpProtocolOptions": autoHTTP,
		}
	}

	return c, cla, nil
}

func newEndpointAssignment(name string, endpoints []resource.Endpoint) (*endpointv3.ClusterLoadAssignment, int) {
	locality := &endpointv3.LocalityLbEndpoints{}
	dnsCount := 0
	for _, ep := range endpoints {
		if _, err := netip.ParseAddr(ep.Address); err != nil {
			dnsCount++
		}

		weight := uint32(max(ep.Weight, 1))
		locality.LbEndpoints = append(locality.LbEndpoints, &endpointv3.LbEndpoint{
			HostIdentifier: &endpointv3.LbEndpoint_Endpoint{Endpoint: &endpointv3.Endpoint{
				Address:  socketAddress(ep.Address, ep.Port),
				Hostname: net.JoinHostPort(ep.Address, strconv.Itoa(int(ep.Port))),
			}},
			LoadBalancingWeight: wrapperspb.UInt32(weight),
		})
	}

	return &endpointv3.ClusterLoadAssignment{
		ClusterName: name,
		Endpoints:   []*endpointv3.LocalityLbEndpoints{locality},
	}, dnsCount
}

func newGRPCSocketCluster(name, socket string, timeout time.Duration) (*clusterv3.Cluster, error) {
	return newH2CSocketCluster(name, socket, timeout, 0)
}

func newH2CSocketCluster(name, socket string, timeout time.Duration, maxStreams uint32) (*clusterv3.Cluster, error) {
	h2Opts := &corev3.Http2ProtocolOptions{}
	if maxStreams > 0 {
		h2Opts.MaxConcurrentStreams = wrapperspb.UInt32(maxStreams)
	}

	protocol, err := anypb.New(&upstreamhttpv3.HttpProtocolOptions{
		UpstreamProtocolOptions: &upstreamhttpv3.HttpProtocolOptions_ExplicitHttpConfig_{
			ExplicitHttpConfig: &upstreamhttpv3.HttpProtocolOptions_ExplicitHttpConfig{
				ProtocolConfig: &upstreamhttpv3.HttpProtocolOptions_ExplicitHttpConfig_Http2ProtocolOptions{
					Http2ProtocolOptions: h2Opts,
				},
			},
		},
	})
	if err != nil {
		return nil, fmt.Errorf("marshal H2C protocol options for %q: %w", name, err)
	}

	return &clusterv3.Cluster{
		Name:                 name,
		ClusterDiscoveryType: &clusterv3.Cluster_Type{Type: clusterv3.Cluster_STATIC},
		ConnectTimeout:       durationpb.New(timeout),
		TypedExtensionProtocolOptions: map[string]*anypb.Any{
			"envoy.extensions.upstreams.http.v3.HttpProtocolOptions": protocol,
		},
		LoadAssignment: &endpointv3.ClusterLoadAssignment{
			ClusterName: name,
			Endpoints: []*endpointv3.LocalityLbEndpoints{{LbEndpoints: []*endpointv3.LbEndpoint{{
				HostIdentifier: &endpointv3.LbEndpoint_Endpoint{Endpoint: &endpointv3.Endpoint{
					Address: &corev3.Address{Address: &corev3.Address_Pipe{Pipe: &corev3.Pipe{Path: socket}}},
				}},
			}}}},
		},
	}, nil
}

func newDownstreamTLSSocket(secret string) (*corev3.TransportSocket, error) {
	tlsCtx := &tlsv3.DownstreamTlsContext{CommonTlsContext: &tlsv3.CommonTlsContext{
		TlsParams:                      &tlsv3.TlsParameters{TlsMinimumProtocolVersion: tlsv3.TlsParameters_TLSv1_2},
		AlpnProtocols:                  []string{"h2", "http/1.1"},
		TlsCertificateSdsSecretConfigs: []*tlsv3.SdsSecretConfig{{Name: secret, SdsConfig: adsConfigSource()}},
	}}
	config, err := anypb.New(tlsCtx)
	if err != nil {
		return nil, fmt.Errorf("marshal downstream TLS context: %w", err)
	}

	return &corev3.TransportSocket{
		Name:       "envoy.transport_sockets.tls",
		ConfigType: &corev3.TransportSocket_TypedConfig{TypedConfig: config},
	}, nil
}

func newUpstreamTLSSocket(sni, customCAPEM, systemCABundle string, insecureSkipVerify bool) (*corev3.TransportSocket, error) {
	common := &tlsv3.CommonTlsContext{
		TlsParams:     &tlsv3.TlsParameters{TlsMinimumProtocolVersion: tlsv3.TlsParameters_TLSv1_2},
		AlpnProtocols: []string{"h2", "http/1.1"},
	}

	if !insecureSkipVerify {
		var trustedCA *corev3.DataSource
		if customCAPEM != "" {
			trustedCA = &corev3.DataSource{
				Specifier: &corev3.DataSource_InlineString{InlineString: customCAPEM},
			}
		} else {
			trustedCA = &corev3.DataSource{
				Specifier: &corev3.DataSource_Filename{Filename: systemCABundle},
			}
		}

		validation := &tlsv3.CertificateValidationContext{
			TrustedCa: trustedCA,
		}
		if sni != "" {
			validation.MatchTypedSubjectAltNames = []*tlsv3.SubjectAltNameMatcher{{
				SanType: tlsv3.SubjectAltNameMatcher_DNS,
				Matcher: &matcherv3.StringMatcher{
					MatchPattern: &matcherv3.StringMatcher_Exact{Exact: sni},
				},
			}}
		}

		common.ValidationContextType = &tlsv3.CommonTlsContext_ValidationContext{
			ValidationContext: validation,
		}
	}

	tlsCtx := &tlsv3.UpstreamTlsContext{
		Sni:              sni,
		CommonTlsContext: common,
	}
	config, err := anypb.New(tlsCtx)
	if err != nil {
		return nil, fmt.Errorf("marshal upstream TLS context: %w", err)
	}

	return &corev3.TransportSocket{
		Name:       "envoy.transport_sockets.tls",
		ConfigType: &corev3.TransportSocket_TypedConfig{TypedConfig: config},
	}, nil
}

func newTLSSecret(name, certPEM, keyPEM string) *tlsv3.Secret {
	return &tlsv3.Secret{
		Name: name,
		Type: &tlsv3.Secret_TlsCertificate{TlsCertificate: &tlsv3.TlsCertificate{
			CertificateChain: &corev3.DataSource{Specifier: &corev3.DataSource_InlineString{InlineString: certPEM}},
			PrivateKey:       &corev3.DataSource{Specifier: &corev3.DataSource_InlineString{InlineString: keyPEM}},
		}},
	}
}

func misdirectedHost() *routev3.VirtualHost {
	return &routev3.VirtualHost{
		Name:    "misdirected",
		Domains: []string{"*"},
		Routes: []*routev3.Route{{
			Match: &routev3.RouteMatch{PathSpecifier: &routev3.RouteMatch_Prefix{Prefix: "/"}},
			Action: &routev3.Route_DirectResponse{DirectResponse: &routev3.DirectResponseAction{
				Status: http.StatusMisdirectedRequest,
			}},
		}},
	}
}

func compareHTTPRoutes(a, b compiledHTTPRoute) int {
	if a.pathType != b.pathType {
		if a.pathType == resource.PathMatchExact {
			return -1
		}

		if b.pathType == resource.PathMatchExact {
			return 1
		}

		return cmp.Compare(a.pathType, b.pathType)
	}

	if a.pathType == resource.PathMatchPrefix && len(a.path) != len(b.path) {
		return cmp.Compare(len(b.path), len(a.path))
	}

	return 0
}

func newHTTPRouteMatch(pathType resource.PathMatchType, path string) (*routev3.RouteMatch, error) {
	match := &routev3.RouteMatch{}
	switch pathType {
	case resource.PathMatchExact:
		match.PathSpecifier = &routev3.RouteMatch_Path{Path: path}
	case resource.PathMatchPrefix:
		if path == "/" {
			match.PathSpecifier = &routev3.RouteMatch_Prefix{Prefix: path}
		} else {
			match.PathSpecifier = &routev3.RouteMatch_PathSeparatedPrefix{PathSeparatedPrefix: path}
		}
	default:
		return nil, fmt.Errorf("unsupported path match type %q", pathType)
	}

	return match, nil
}

func exactHeader(name, value string) *routev3.HeaderMatcher {
	return &routev3.HeaderMatcher{
		Name: name,
		HeaderMatchSpecifier: &routev3.HeaderMatcher_StringMatch{StringMatch: &matcherv3.StringMatcher{
			MatchPattern: &matcherv3.StringMatcher_Exact{Exact: value},
		}},
	}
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
