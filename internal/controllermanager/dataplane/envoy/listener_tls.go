package envoy

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"

	corev3 "github.com/envoyproxy/go-control-plane/envoy/config/core/v3"
	listenerv3 "github.com/envoyproxy/go-control-plane/envoy/config/listener/v3"
	routev3 "github.com/envoyproxy/go-control-plane/envoy/config/route/v3"
	tlsinspectorv3 "github.com/envoyproxy/go-control-plane/envoy/extensions/filters/listener/tls_inspector/v3"
	tlsv3 "github.com/envoyproxy/go-control-plane/envoy/extensions/transport_sockets/tls/v3"
	"google.golang.org/protobuf/types/known/anypb"

	"github.com/lgc202/ingate/internal/controllermanager/dataplane"
)

func newHTTPSListener(config dataplane.Listener, accessLogEnabled bool) (*listenerv3.Listener, error) {
	inspector, err := anypb.New(&tlsinspectorv3.TlsInspector{})
	if err != nil {
		return nil, fmt.Errorf("marshal TLS inspector: %w", err)
	}

	listener := &listenerv3.Listener{
		Name:    "listener/" + strconv.FormatInt(int64(config.Port), 10),
		Address: socketAddress(listenerAddress, config.Port),
		ListenerFilters: []*listenerv3.ListenerFilter{{
			Name:       "envoy.filters.listener.tls_inspector",
			ConfigType: &listenerv3.ListenerFilter_TypedConfig{TypedConfig: inspector},
		}},
	}
	for _, host := range config.Hosts {
		if host.Hostname == "" || host.TLS == nil || host.TLS.Name == "" {
			return nil, errors.New("HTTPS host requires a hostname and certificate reference")
		}

		socket, err := newDownstreamTLSSocket(host.TLS.Name)
		if err != nil {
			return nil, err
		}

		filter, err := newHTTPFilter(config.Port, httpsRouteName(config.Port, host.Hostname), accessLogEnabled)
		if err != nil {
			return nil, err
		}

		listener.FilterChains = append(listener.FilterChains, &listenerv3.FilterChain{
			FilterChainMatch: &listenerv3.FilterChainMatch{
				ServerNames: []string{host.Hostname}, TransportProtocol: "tls",
			},
			Filters: []*listenerv3.Filter{filter}, TransportSocket: socket,
		})
	}

	if err := listener.ValidateAll(); err != nil {
		return nil, fmt.Errorf("validate HTTPS listener %q: %w", listener.Name, err)
	}

	return listener, nil
}

func httpsRouteName(port int32, hostname string) string {
	return routeName(port) + "/https/" + hostname
}

func newDownstreamTLSSocket(secret string) (*corev3.TransportSocket, error) {
	context := &tlsv3.DownstreamTlsContext{CommonTlsContext: &tlsv3.CommonTlsContext{
		TlsParams:                      &tlsv3.TlsParameters{TlsMinimumProtocolVersion: tlsv3.TlsParameters_TLSv1_2},
		AlpnProtocols:                  []string{"h2", "http/1.1"},
		TlsCertificateSdsSecretConfigs: []*tlsv3.SdsSecretConfig{{Name: secret, SdsConfig: adsConfigSource()}},
	}}
	config, err := anypb.New(context)
	if err != nil {
		return nil, fmt.Errorf("marshal downstream TLS context: %w", err)
	}

	return &corev3.TransportSocket{
		Name:       "envoy.transport_sockets.tls",
		ConfigType: &corev3.TransportSocket_TypedConfig{TypedConfig: config},
	}, nil
}

// misdirectedHost 让复用 HTTP/2 连接的客户端换用对应 SNI 的连接重试。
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

func newTLSSecret(settings dataplane.ListenerTLSSettings) *tlsv3.Secret {
	return &tlsv3.Secret{
		Name: settings.Name,
		Type: &tlsv3.Secret_TlsCertificate{TlsCertificate: &tlsv3.TlsCertificate{
			CertificateChain: &corev3.DataSource{Specifier: &corev3.DataSource_InlineString{InlineString: settings.Certificate}},
			PrivateKey:       &corev3.DataSource{Specifier: &corev3.DataSource_InlineString{InlineString: settings.PrivateKey}},
		}},
	}
}
