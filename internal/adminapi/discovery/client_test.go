package discovery

import (
	"crypto/x509"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
)

func TestClientUsesSNIAsHTTPHost(t *testing.T) {
	const serverName = "example.com"
	peer := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != serverName || r.TLS.ServerName != serverName {
			t.Errorf("discovery HTTP host = %q, TLS SNI = %q, want %q for both", r.Host, r.TLS.ServerName, serverName)
		}

		_, _ = fmt.Fprint(w, "ok")
	}))
	t.Cleanup(peer.Close)

	roots := x509.NewCertPool()
	roots.AddCert(peer.Certificate())

	client := newHTTPClient(&gatewayv1alpha1.BackendTLSSettings{SNI: serverName}, 8)
	client.Transport.(*transport).base.TLSClientConfig.RootCAs = roots

	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, peer.URL, nil)
	if err != nil {
		t.Fatalf("build discovery request: %v", err)
	}

	response, err := client.Do(req)
	if err != nil {
		t.Fatalf("discovery request through TLS = %v, want nil", err)
	}

	defer func() { _ = response.Body.Close() }()

	body, err := io.ReadAll(response.Body)
	if err != nil || string(body) != "ok" {
		t.Errorf("discovery response = %q, %v, want ok, nil", body, err)
	}
}
