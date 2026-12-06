package envoy

import (
	"net/http"
	"testing"

	listenerv3 "github.com/envoyproxy/go-control-plane/envoy/config/listener/v3"
	routev3 "github.com/envoyproxy/go-control-plane/envoy/config/route/v3"
	tlsv3 "github.com/envoyproxy/go-control-plane/envoy/extensions/transport_sockets/tls/v3"
	resourcev3 "github.com/envoyproxy/go-control-plane/pkg/resource/v3"

	"github.com/lgc202/ingate/internal/controllermanager/dataplane"
)

func TestHTTPSListenerCertificateRotation(t *testing.T) {
	const port = 443
	const primary = "one.example.com"
	const other = "two.example.com"
	const name = "tls/team-a/edge"
	certificate := &dataplane.ListenerTLSSettings{Name: name, Certificate: "old chain", PrivateKey: "old key"}
	config := dataplane.Config{Listeners: []dataplane.Listener{{
		Port: port,
		Hosts: []dataplane.Host{
			{Name: "gateway/team-a/edge/listener/one", Hostname: primary, TLS: certificate},
			{Name: "gateway/team-a/edge/listener/two", Hostname: other, TLS: certificate},
		},
	}}}
	publisher := NewPublisher("", "")

	if err := publisher.Publish(t.Context(), config); err != nil {
		t.Fatal(err)
	}

	before, err := publisher.cache.GetSnapshot(sharedDataPlaneCluster)
	if err != nil {
		t.Fatal(err)
	}

	listener := before.GetResources(resourcev3.ListenerType)["listener/443"].(*listenerv3.Listener)
	if len(listener.GetFilterChains()) != 2 || len(listener.GetListenerFilters()) != 1 ||
		listener.GetFilterChains()[0].GetFilterChainMatch().GetServerNames()[0] != primary {
		t.Fatal("HTTPS listener should select a filter chain by exact SNI")
	}

	routes := before.GetResources(resourcev3.RouteType)
	first := routes[httpsRouteName(port, primary)].(*routev3.RouteConfiguration)
	virtualHosts := first.GetVirtualHosts()
	if len(virtualHosts) != 2 || virtualHosts[0].GetDomains()[0] != primary {
		t.Fatal("HTTPS route configuration must contain the matching SNI host and a fallback")
	}

	fallback := virtualHosts[1]
	if fallback.GetDomains()[0] != "*" || fallback.GetRoutes()[0].GetDirectResponse().GetStatus() != http.StatusMisdirectedRequest {
		t.Error("a different authority must receive 421 Misdirected Request")
	}

	secret := before.GetResources(resourcev3.SecretType)[name].(*tlsv3.Secret)
	if len(before.GetResources(resourcev3.SecretType)) != 1 || secret.GetTlsCertificate().GetCertificateChain().GetInlineString() != "old chain" {
		t.Fatal("both listeners should share the same SDS resource")
	}

	certificate.Certificate, certificate.PrivateKey = "new chain", "new key"
	if err := publisher.Publish(t.Context(), config); err != nil {
		t.Fatal(err)
	}

	after, err := publisher.cache.GetSnapshot(sharedDataPlaneCluster)
	if err != nil {
		t.Fatal(err)
	}

	for _, resource := range []resourcev3.Type{resourcev3.ListenerType, resourcev3.RouteType} {
		if after.GetVersion(resource) != before.GetVersion(resource) {
			t.Errorf("certificate rotation changed %s", resource)
		}
	}

	updated := after.GetResources(resourcev3.SecretType)[name].(*tlsv3.Secret)
	if updated.GetTlsCertificate().GetCertificateChain().GetInlineString() != "new chain" ||
		after.GetVersion(resourcev3.SecretType) == before.GetVersion(resourcev3.SecretType) ||
		secret.GetTlsCertificate().GetCertificateChain().GetInlineString() != "old chain" {
		t.Error("rotation should replace only the SDS resource")
	}
}
