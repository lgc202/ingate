package validation

import (
	"slices"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/lgc202/ingate/pkg/apis/gateway"
)

func TestValidateGateway(t *testing.T) {
	base := gateway.Gateway{
		ObjectMeta: metav1.ObjectMeta{Namespace: "team-a", Name: "gateway-1"},
		Spec: gateway.GatewaySpec{
			Listeners: []gateway.Listener{{Name: "http", Protocol: gateway.ProtocolHTTP, Port: 8080}},
		},
	}

	tlsListener := gateway.Listener{
		Name: "https", Protocol: gateway.ProtocolHTTPS, Port: 443, Hostname: "api.example.com",
		TLS: &gateway.ListenerTLSConfig{CertificateRefs: []gateway.SecretObjectReference{{Name: "edge-certificate"}}},
	}

	tests := []struct {
		name       string
		update     func(*gateway.Gateway)
		wantFields []string
	}{
		{name: "valid", wantFields: nil},
		{
			name:   "HTTPS with a certificate",
			update: func(g *gateway.Gateway) { g.Spec.Listeners = append(g.Spec.Listeners, tlsListener) },
		},
		{
			name: "HTTPS without a certificate",
			update: func(g *gateway.Gateway) {
				g.Spec.Listeners[0] = tlsListener
				g.Spec.Listeners[0].TLS = nil
			},
			wantFields: []string{"spec.listeners[0].tls"},
		},
		{
			name: "HTTPS with an IP address instead of a DNS hostname",
			update: func(g *gateway.Gateway) {
				g.Spec.Listeners[0] = tlsListener
				g.Spec.Listeners[0].Hostname = "127.0.0.1"
			},
			wantFields: []string{"spec.listeners[0].hostname"},
		},
		{
			name: "HTTP and HTTPS cannot share a port",
			update: func(g *gateway.Gateway) {
				g.Spec.Listeners[0].Hostname = "plain.example.com"
				g.Spec.Listeners[0].Port = 443
				g.Spec.Listeners = append(g.Spec.Listeners, tlsListener)
			},
			wantFields: []string{"spec.listeners[1]"},
		},
		{
			name:       "missing namespace",
			update:     func(g *gateway.Gateway) { g.Namespace = "" },
			wantFields: []string{"metadata.namespace"},
		},
		{
			name:       "invalid namespace",
			update:     func(g *gateway.Gateway) { g.Namespace = "Team.A" },
			wantFields: []string{"metadata.namespace"},
		},
		{
			name:       "empty listeners",
			update:     func(g *gateway.Gateway) { g.Spec.Listeners = nil },
			wantFields: []string{"spec.listeners"},
		},
		{
			name:       "duplicate name",
			update:     func(g *gateway.Gateway) { g.Spec.Listeners = append(g.Spec.Listeners, g.Spec.Listeners[0]) },
			wantFields: []string{"spec.listeners[1].name"},
		},
		{
			name: "overlapping wildcard host",
			update: func(g *gateway.Gateway) {
				g.Spec.Listeners = append(g.Spec.Listeners, gateway.Listener{
					Name: "other", Protocol: gateway.ProtocolHTTP, Port: 8080, Hostname: "api.example.com",
				})
			},
			wantFields: []string{"spec.listeners[1]"},
		},
		{
			name: "distinct hosts on same port",
			update: func(g *gateway.Gateway) {
				g.Spec.Listeners[0].Hostname = "one.example.com"
				g.Spec.Listeners = append(g.Spec.Listeners, gateway.Listener{
					Name: "other", Protocol: gateway.ProtocolHTTP, Port: 8080, Hostname: "two.example.com",
				})
			},
		},
		{
			name:       "unsupported protocol",
			update:     func(g *gateway.Gateway) { g.Spec.Listeners[0].Protocol = "TCP" },
			wantFields: []string{"spec.listeners[0].protocol"},
		},
		{
			name:       "invalid port",
			update:     func(g *gateway.Gateway) { g.Spec.Listeners[0].Port = 0 },
			wantFields: []string{"spec.listeners[0].port"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			candidate := *base.DeepCopy()
			if tt.update != nil {
				tt.update(&candidate)
			}

			errs := ValidateGateway(&candidate)
			var gotFields []string
			for _, err := range errs {
				gotFields = append(gotFields, err.Field)
			}

			if !slices.Equal(gotFields, tt.wantFields) {
				t.Errorf("ValidateGateway(%q) fields = %v, want %v", tt.name, gotFields, tt.wantFields)
			}
		})
	}
}
