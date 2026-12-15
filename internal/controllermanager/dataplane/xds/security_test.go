package xds

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"errors"
	"io"
	"net"
	"os"
	"sync"
	"testing"
	"time"

	corev3 "github.com/envoyproxy/go-control-plane/envoy/config/core/v3"
	tlsv3 "github.com/envoyproxy/go-control-plane/envoy/extensions/transport_sockets/tls/v3"
	discoveryv3 "github.com/envoyproxy/go-control-plane/envoy/service/discovery/v3"
	resourcev3 "github.com/envoyproxy/go-control-plane/pkg/resource/v3"
	"github.com/go-logr/logr"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"

	"github.com/lgc202/ingate/internal/controllermanager/dataplane"
	"github.com/lgc202/ingate/internal/pkg/aidataplane"
	aidataplanev1 "github.com/lgc202/ingate/internal/pkg/rpc/gen/aidataplane/v1"
	"github.com/lgc202/ingate/internal/pkg/testcert"
)

const testSDSSecret = "tls/team-a/edge"

func TestServerMutualTLSAuthorization(t *testing.T) {
	ca := testcert.NewAuthority(t)
	serverCertificate := ca.Issue(t, x509.Certificate{
		DNSNames:    []string{"controller.ingate.internal"},
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	})
	clients := map[string]string{
		"envoy.ingate.internal":    "envoy",
		"ai-proxy.ingate.internal": "ai-proxy",
		"cn-only":                  "ai-proxy",
	}
	security, err := LoadSecurity(SecurityConfig{
		CertificateFile: serverCertificate.CertificateFile,
		PrivateKeyFile:  serverCertificate.PrivateKeyFile,
		ClientCAFile:    ca.File,
		Clients:         clients,
	})
	if err != nil {
		t.Fatalf("LoadSecurity(): %v", err)
	}

	// 启动选项必须拥有自己的授权名单，调用方后续修改原 map 不应扩大权限。
	clients["ai-proxy.ingate.internal"] = "envoy"
	listener := startSecureTestADS(t, security)
	roots := testRoots(t, ca.File)
	otherCA := testcert.NewAuthority(t)

	for _, tt := range []struct {
		name       string
		dnsName    string
		commonName string
		typeURL    string
		cluster    string
		issuer     *testcert.Authority
		want       codes.Code
	}{
		{name: "Envoy native resources", dnsName: "envoy.ingate.internal", typeURL: resourcev3.ClusterType, want: codes.OK},
		{name: "Envoy certificates", dnsName: "envoy.ingate.internal", typeURL: resourcev3.SecretType, want: codes.OK},
		{name: "AI Proxy cannot read certificates", dnsName: "ai-proxy.ingate.internal", typeURL: resourcev3.SecretType, want: codes.PermissionDenied},
		{name: "AI Proxy resources", dnsName: "ai-proxy.ingate.internal", typeURL: aidataplane.ResourceType, want: codes.OK},
		{name: "AI Proxy cannot claim Envoy", dnsName: "ai-proxy.ingate.internal", typeURL: resourcev3.ClusterType, want: codes.PermissionDenied},
		{name: "Envoy cannot read AI resources", dnsName: "envoy.ingate.internal", typeURL: aidataplane.ResourceType, want: codes.PermissionDenied},
		{name: "unknown identity", dnsName: "unknown.ingate.internal", typeURL: aidataplane.ResourceType, want: codes.PermissionDenied},
		{name: "Common Name grants no role", commonName: "cn-only", typeURL: aidataplane.ResourceType, want: codes.PermissionDenied},
		{name: "wildcard SAN grants no role", dnsName: "*.ingate.internal", typeURL: aidataplane.ResourceType, want: codes.PermissionDenied},
		{name: "wrong data plane group", dnsName: "ai-proxy.ingate.internal", typeURL: aidataplane.ResourceType, cluster: "other-group", want: codes.PermissionDenied},
		{name: "unknown resource type", dnsName: "envoy.ingate.internal", typeURL: "type.googleapis.com/unknown.Resource", want: codes.PermissionDenied},
		{name: "untrusted issuer", dnsName: "ai-proxy.ingate.internal", typeURL: aidataplane.ResourceType, issuer: otherCA, want: codes.Unavailable},
	} {
		t.Run(tt.name, func(t *testing.T) {
			issuer := tt.issuer
			if issuer == nil {
				issuer = ca
			}

			template := x509.Certificate{
				Subject:     pkix.Name{CommonName: tt.commonName},
				ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
			}
			if tt.dnsName != "" {
				template.DNSNames = []string{tt.dnsName}
			}

			pair := issuer.Issue(t, template)
			certificate, err := tls.LoadX509KeyPair(pair.CertificateFile, pair.PrivateKeyFile)
			if err != nil {
				t.Fatalf("load test client certificate: %v", err)
			}

			cluster := tt.cluster
			if cluster == "" {
				cluster = sharedDataPlaneCluster
			}

			transport := &tls.Config{
				MinVersion:   tls.VersionTLS12,
				RootCAs:      roots,
				ServerName:   "controller.ingate.internal",
				Certificates: []tls.Certificate{certificate},
			}
			request := &discoveryv3.DeltaDiscoveryRequest{
				Node:    &corev3.Node{Id: "claimed-envoy", Cluster: cluster},
				TypeUrl: tt.typeURL,
			}
			if tt.typeURL == resourcev3.SecretType {
				request.ResourceNamesSubscribe = []string{testSDSSecret}
			}

			response, err := secureTestRequest(t, listener, transport, request)

			if got := status.Code(err); got != tt.want {
				t.Fatalf("Delta ADS status = %s, want %s (error %v)", got, tt.want, err)
			}

			if tt.want == codes.OK && response.GetTypeUrl() != tt.typeURL {
				t.Errorf("Delta ADS type = %q, want %q", response.GetTypeUrl(), tt.typeURL)
			}

			if tt.want == codes.OK && tt.typeURL == resourcev3.SecretType {
				if len(response.GetResources()) != 1 {
					t.Fatalf("Envoy received %d SDS resources, want 1", len(response.GetResources()))
				}

				secret := new(tlsv3.Secret)
				if err := response.GetResources()[0].GetResource().UnmarshalTo(secret); err != nil {
					t.Fatalf("decode SDS Secret: %v", err)
				}

				if secret.GetName() != testSDSSecret || secret.GetTlsCertificate().GetPrivateKey().GetInlineString() != "example key" {
					t.Error("authenticated Envoy did not receive the requested TLS Secret")
				}
			}

			if tt.want == codes.OK && tt.typeURL == aidataplane.ResourceType {
				found := false
				for _, resource := range response.Resources {
					message := new(aidataplanev1.Resource)
					if err := resource.Resource.UnmarshalTo(message); err != nil {
						t.Fatalf("decode secure resource: %v", err)
					}

					if message.GetAuthentication().GetApiKey() == "sk-example" {
						found = true
					}
				}

				if !found {
					t.Error("authenticated AI Proxy did not receive the credential resource")
				}
			}
		})
	}

	validPair := ca.Issue(t, x509.Certificate{
		DNSNames:    []string{"ai-proxy.ingate.internal"},
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
	})
	validCertificate, err := tls.LoadX509KeyPair(validPair.CertificateFile, validPair.PrivateKeyFile)
	if err != nil {
		t.Fatalf("load valid test client certificate: %v", err)
	}

	for _, tt := range []struct {
		name, serverName string
		roots            *x509.CertPool
		certificates     []tls.Certificate
	}{
		{name: "missing client certificate", serverName: "controller.ingate.internal", roots: roots},
		{name: "wrong server name", serverName: "other.ingate.internal", roots: roots, certificates: []tls.Certificate{validCertificate}},
		{name: "untrusted server", serverName: "controller.ingate.internal", roots: testRoots(t, otherCA.File), certificates: []tls.Certificate{validCertificate}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			transport := &tls.Config{
				MinVersion:   tls.VersionTLS12,
				ServerName:   tt.serverName,
				RootCAs:      tt.roots,
				Certificates: tt.certificates,
			}

			_, err := secureTestRequest(t, listener, transport, &discoveryv3.DeltaDiscoveryRequest{
				Node:    &corev3.Node{Id: "untrusted", Cluster: sharedDataPlaneCluster},
				TypeUrl: aidataplane.ResourceType,
			})

			if got := status.Code(err); got != codes.Unavailable {
				t.Errorf("Delta ADS handshake status = %s, want Unavailable (error %v)", got, err)
			}
		})
	}

	for _, tt := range []struct {
		name    string
		request *discoveryv3.DeltaDiscoveryRequest
	}{
		{name: "later type switch", request: &discoveryv3.DeltaDiscoveryRequest{TypeUrl: resourcev3.ClusterType}},
		{
			name: "later group switch",
			request: &discoveryv3.DeltaDiscoveryRequest{
				Node:    &corev3.Node{Id: "claimed-envoy", Cluster: "other-group"},
				TypeUrl: aidataplane.ResourceType,
			},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			transport := &tls.Config{
				MinVersion:   tls.VersionTLS12,
				ServerName:   "controller.ingate.internal",
				RootCAs:      roots,
				Certificates: []tls.Certificate{validCertificate},
			}
			stream, err := newSecureTestStream(t, listener, transport)
			if err != nil {
				t.Fatalf("open authorized stream: %v", err)
			}

			sendTestDelta(t, stream, &discoveryv3.DeltaDiscoveryRequest{
				Node:    &corev3.Node{Id: "claimed-envoy", Cluster: sharedDataPlaneCluster},
				TypeUrl: aidataplane.ResourceType,
			})
			first := receiveTestDelta(t, stream)
			tt.request.ResponseNonce = first.Nonce

			sendTestDelta(t, stream, tt.request)
			_, err = stream.Recv()
			if got := status.Code(err); got != codes.PermissionDenied {
				t.Errorf("later request status = %s, want PermissionDenied (error %v)", got, err)
			}
		})
	}
}

func startSecureTestADS(t *testing.T, security *Security) *bufconn.Listener {
	t.Helper()

	publisher := NewPublisher("", "", security)
	authentication := &aidataplanev1.Resource{
		Name: "authentication/team-a/key",
		Payload: &aidataplanev1.Resource_Authentication{Authentication: &aidataplanev1.Authentication{
			ApiKey: "sk-example",
		}},
	}
	ai := emptyAIConfig()
	config := twoPortConfig()
	host := &config.Listeners[0].Hosts[0]
	host.Hostname = "api.example.com"
	host.TLS = &dataplane.ListenerTLSSettings{
		Name: testSDSSecret, Certificate: "example certificate", PrivateKey: "example key",
	}
	httpErr, aiErr := publisher.PublishTopology(t.Context(), config, &ai, aiResourceMap([]*aidataplanev1.Resource{authentication}))
	if httpErr != nil || aiErr != nil {
		t.Fatalf("publish initial configuration: %v / %v", httpErr, aiErr)
	}

	listener := bufconn.Listen(1 << 20)
	server := NewServer("", publisher, logr.Discard()).newGRPCServer(t.Context())
	var worker sync.WaitGroup
	worker.Go(func() {
		if err := server.Serve(listener); err != nil {
			t.Errorf("serve secure test ADS: %v", err)
		}
	})
	t.Cleanup(func() {
		server.Stop()
		worker.Wait()
	})

	return listener
}

func secureTestRequest(
	t *testing.T,
	listener *bufconn.Listener,
	transport *tls.Config,
	request *discoveryv3.DeltaDiscoveryRequest,
) (*discoveryv3.DeltaDiscoveryResponse, error) {
	t.Helper()
	stream, err := newSecureTestStream(t, listener, transport)
	if err != nil {
		return nil, err
	}

	if err := stream.Send(request); err != nil && !errors.Is(err, io.EOF) {
		return nil, err
	}

	return stream.Recv()
}

func newSecureTestStream(
	t *testing.T,
	listener *bufconn.Listener,
	transport *tls.Config,
) (discoveryv3.AggregatedDiscoveryService_DeltaAggregatedResourcesClient, error) {
	t.Helper()

	connection, err := grpc.NewClient("passthrough:///secure-test-ads",
		grpc.WithTransportCredentials(credentials.NewTLS(transport)),
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) { return listener.DialContext(ctx) }),
	)
	if err != nil {
		t.Fatalf("create secure test ADS client: %v", err)
	}

	t.Cleanup(func() {
		if err := connection.Close(); err != nil {
			t.Errorf("close secure test ADS client: %v", err)
		}
	})
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	t.Cleanup(cancel)

	return discoveryv3.NewAggregatedDiscoveryServiceClient(connection).DeltaAggregatedResources(ctx)
}

func testRoots(t *testing.T, path string) *x509.CertPool {
	t.Helper()

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read test CA: %v", err)
	}

	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(data) {
		t.Fatal("test CA contains no certificates")
	}

	return roots
}

func TestServerReloadsCertificateAndClientCA(t *testing.T) {
	const serverName = "controller.ingate.internal"
	const clientName = "envoy.ingate.internal"
	serverTemplate := x509.Certificate{
		DNSNames: []string{serverName}, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	clientTemplate := x509.Certificate{
		DNSNames: []string{clientName}, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
	}
	first, second := testcert.NewAuthority(t), testcert.NewAuthority(t)
	serverPair := first.Issue(t, serverTemplate)
	rotatedPair := second.Issue(t, serverTemplate)
	security, err := LoadSecurity(SecurityConfig{
		CertificateFile: serverPair.CertificateFile, PrivateKeyFile: serverPair.PrivateKeyFile,
		ClientCAFile: first.File, Clients: map[string]string{clientName: "envoy"},
	})
	if err != nil {
		t.Fatalf("load initial ADS TLS settings: %v", err)
	}

	listener := startSecureTestADS(t, security)
	request := func(issuer *testcert.Authority, roots *x509.CertPool) error {
		t.Helper()

		pair := issuer.Issue(t, clientTemplate)
		cert, err := tls.LoadX509KeyPair(pair.CertificateFile, pair.PrivateKeyFile)
		if err != nil {
			t.Fatalf("load ADS test identity: %v", err)
		}

		_, err = secureTestRequest(t, listener, &tls.Config{
			MinVersion: tls.VersionTLS12, ServerName: serverName, RootCAs: roots,
			Certificates: []tls.Certificate{cert},
		}, &discoveryv3.DeltaDiscoveryRequest{
			Node: &corev3.Node{Id: "certificate-rotation", Cluster: sharedDataPlaneCluster}, TypeUrl: resourcev3.ClusterType,
		})

		return err
	}

	if err := request(first, testRoots(t, first.File)); err != nil {
		t.Fatalf("initial TLS handshake: %v", err)
	}

	replaceTestPEM(t, serverPair.CertificateFile, rotatedPair.CertificateFile)
	replaceTestPEM(t, serverPair.PrivateKeyFile, rotatedPair.PrivateKeyFile)
	replaceTestPEM(t, first.File, second.File)
	roots := testRoots(t, second.File)
	if err := request(second, roots); err != nil {
		t.Errorf("new ADS handshake after rotation: %v, want acceptance with rotated cert and CA", err)
	}

	if err := request(first, roots); status.Code(err) != codes.Unavailable {
		t.Errorf("new ADS handshake with previous client CA: %v, want rejection", err)
	}
}

func TestSecurityCachesAndFallsBackDuringPartialRotation(t *testing.T) {
	const serverName = "controller.ingate.internal"
	serverTemplate := x509.Certificate{
		DNSNames: []string{serverName}, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	first, second := testcert.NewAuthority(t), testcert.NewAuthority(t)
	serverPair := first.Issue(t, serverTemplate)
	rotatedPair := second.Issue(t, serverTemplate)
	config := SecurityConfig{
		CertificateFile: serverPair.CertificateFile, PrivateKeyFile: serverPair.PrivateKeyFile,
		ClientCAFile: first.File, Clients: map[string]string{"envoy.ingate.internal": "envoy"},
	}
	stamps, err := statSecurityFiles(config)
	if err != nil {
		t.Fatalf("statSecurityFiles() error = %v", err)
	}

	initial, err := loadTLSConfig(config)
	if err != nil {
		t.Fatalf("loadTLSConfig() error = %v", err)
	}

	cache := &tlsConfigCache{config: config, stamps: stamps, cached: initial}
	firstConfig := cache.get()
	if cachedConfig := cache.get(); cachedConfig != firstConfig {
		t.Errorf("unchanged files returned %p, want cached %p", cachedConfig, firstConfig)
	}

	// 模拟轮换写入中途证书和私钥不匹配或文件损坏：应继续复用最近一次有效配置。
	if err := os.WriteFile(serverPair.CertificateFile, []byte("partial-pem"), 0o600); err != nil {
		t.Fatalf("corrupt certificate file: %v", err)
	}

	if fallbackConfig := cache.get(); fallbackConfig != firstConfig {
		t.Errorf("corrupted cert returned %p, want cached fallback %p", fallbackConfig, firstConfig)
	}

	replaceTestPEM(t, serverPair.CertificateFile, rotatedPair.CertificateFile)
	replaceTestPEM(t, serverPair.PrivateKeyFile, rotatedPair.PrivateKeyFile)
	replaceTestPEM(t, first.File, second.File)
	if rotatedConfig := cache.get(); rotatedConfig == firstConfig {
		t.Error("rotated files reused stale TLS config pointer, want refreshed config")
	}
}

func replaceTestPEM(t *testing.T, destination, source string) {
	t.Helper()

	data, err := os.ReadFile(source)
	if err != nil {
		t.Fatalf("read new PEM file: %v", err)
	}

	if err := os.WriteFile(destination, data, 0600); err != nil {
		t.Fatalf("replace PEM file: %v", err)
	}
}
