package aiproxy

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"errors"
	"io"
	"log/slog"
	"net"
	"os"
	"sync"
	"testing"
	"time"

	discoveryv3 "github.com/envoyproxy/go-control-plane/envoy/service/discovery/v3"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"

	"github.com/lgc202/ingate/internal/aiproxy/conf"
	"github.com/lgc202/ingate/internal/pkg/testcert"
)

type discoveryTLSADS struct {
	discoveryv3.UnimplementedAggregatedDiscoveryServiceServer
	accepted chan *discoveryv3.DeltaDiscoveryRequest
}

func TestConfigLoaderUsesMutualTLS(t *testing.T) {
	ca := testcert.NewAuthority(t)
	serverPair := ca.Issue(t, x509.Certificate{
		DNSNames:    []string{"controller.ingate.internal"},
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	})
	clientPair := ca.Issue(t, x509.Certificate{
		DNSNames:    []string{"ai-proxy.ingate.internal"},
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
	})
	certificate, err := tls.LoadX509KeyPair(serverPair.CertificateFile, serverPair.PrivateKeyFile)
	if err != nil {
		t.Fatalf("load test ADS certificate: %v", err)
	}

	data, err := os.ReadFile(ca.File)
	if err != nil {
		t.Fatalf("read test CA: %v", err)
	}

	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(data) {
		t.Fatal("test CA contains no certificates")
	}

	server := grpc.NewServer(grpc.Creds(credentials.NewTLS(&tls.Config{
		MinVersion:   tls.VersionTLS12,
		ClientAuth:   tls.RequireAndVerifyClientCert,
		ClientCAs:    roots,
		Certificates: []tls.Certificate{certificate},
	})))
	accepted := make(chan *discoveryv3.DeltaDiscoveryRequest, 1)
	discoveryv3.RegisterAggregatedDiscoveryServiceServer(server, &discoveryTLSADS{accepted: accepted})
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen for test ADS: %v", err)
	}

	var serving sync.WaitGroup
	serving.Go(func() {
		if err := server.Serve(listener); err != nil {
			t.Errorf("serve test ADS: %v", err)
		}
	})
	t.Cleanup(func() {
		server.Stop()
		serving.Wait()
	})
	config := &conf.Discovery{
		Address:          listener.Addr().String(),
		NodeId:           "secure-ai-proxy",
		MaxResponseBytes: 1 << 20,
		Tls: &conf.DiscoveryTLS{
			CaFile:          ca.File,
			ServerName:      "controller.ingate.internal",
			CertificateFile: clientPair.CertificateFile,
			PrivateKeyFile:  clientPair.PrivateKeyFile,
		},
	}
	loader, closeDiscovery, err := newConfigLoader(config, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatalf("newConfigLoader(mTLS): %v", err)
	}

	t.Cleanup(func() {
		if err := closeDiscovery(); err != nil {
			t.Errorf("close discovery connection: %v", err)
		}
	})
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	var worker sync.WaitGroup
	worker.Go(func() {
		if err := loader.Run(ctx); err != nil && !errors.Is(err, context.Canceled) {
			t.Errorf("run secure configuration loader: %v", err)
		}
	})
	t.Cleanup(func() {
		cancel()
		worker.Wait()
	})

	select {
	case ack := <-accepted:
		if ack.GetResponseNonce() != "secure-initial" || ack.GetErrorDetail() != nil {
			t.Errorf("secure initial configuration feedback nonce/error = %q/%v, want ACK", ack.GetResponseNonce(), ack.GetErrorDetail())
		}
	case <-ctx.Done():
		t.Fatal("configuration loader did not complete mutual TLS and ACK the initial configuration")
	}

	if _, loaded := loader.Capture(); !loaded {
		t.Error("configuration loader has no accepted view after ACK")
	}
}

func TestConfigLoaderRejectsMissingTLSCertificate(t *testing.T) {
	config := &conf.Discovery{
		Address:          "127.0.0.1:18000",
		NodeId:           "secure-ai-proxy",
		MaxResponseBytes: 1 << 20,
		Tls: &conf.DiscoveryTLS{
			CertificateFile: "missing-certificate",
			PrivateKeyFile:  "missing-key",
		},
	}

	_, _, err := newConfigLoader(config, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if !errors.Is(err, os.ErrNotExist) {
		t.Errorf("newConfigLoader(missing TLS certificate) error = %v, want original NotExist", err)
	}
}

func TestDiscoveryCredentialsReloadClientCertificateOnHandshake(t *testing.T) {
	const serverName = "controller.ingate.internal"
	ca := testcert.NewAuthority(t)
	serverPair := ca.Issue(t, x509.Certificate{
		DNSNames:    []string{serverName},
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	})
	serverCertificate, err := tls.LoadX509KeyPair(serverPair.CertificateFile, serverPair.PrivateKeyFile)
	if err != nil {
		t.Fatal(err)
	}

	caPEM, err := os.ReadFile(ca.File)
	if err != nil {
		t.Fatal(err)
	}

	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(caPEM) {
		t.Fatal("test CA has no certificates")
	}

	original := ca.Issue(t, x509.Certificate{
		Subject:     pkix.Name{CommonName: "original"},
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
	})
	clientCredentials, err := discoveryCredentials(&conf.DiscoveryTLS{
		CertificateFile: original.CertificateFile,
		PrivateKeyFile:  original.PrivateKeyFile,
		CaFile:          ca.File,
		ServerName:      serverName,
	})
	if err != nil {
		t.Fatal(err)
	}

	config := &tls.Config{
		MinVersion:   tls.VersionTLS12,
		Certificates: []tls.Certificate{serverCertificate},
		ClientCAs:    roots,
		ClientAuth:   tls.RequireAndVerifyClientCert,
		NextProtos:   []string{"h2"},
	}
	if got := discoveryPeerName(t, config, clientCredentials, serverName); got != "original" {
		t.Fatalf("initial handshake client identity = %q, want original", got)
	}

	rotated := ca.Issue(t, x509.Certificate{
		Subject:     pkix.Name{CommonName: "rotated"},
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
	})
	for _, files := range [][2]string{
		{rotated.CertificateFile, original.CertificateFile},
		{rotated.PrivateKeyFile, original.PrivateKeyFile},
	} {
		if err := os.Rename(files[0], files[1]); err != nil {
			t.Fatal(err)
		}
	}

	if got := discoveryPeerName(t, config, clientCredentials, serverName); got != "rotated" {
		t.Errorf("next handshake client identity = %q, want rotated", got)
	}
}

func (s *discoveryTLSADS) DeltaAggregatedResources(stream discoveryv3.AggregatedDiscoveryService_DeltaAggregatedResourcesServer) error {
	request, err := stream.Recv()
	if err != nil {
		return err
	}

	if err := stream.Send(&discoveryv3.DeltaDiscoveryResponse{TypeUrl: request.TypeUrl, Nonce: "secure-initial"}); err != nil {
		return err
	}

	ack, err := stream.Recv()
	if err != nil {
		return err
	}

	select {
	case s.accepted <- ack:
	case <-stream.Context().Done():
		return stream.Context().Err()
	}

	<-stream.Context().Done()

	return stream.Context().Err()
}

func discoveryPeerName(t *testing.T, config *tls.Config, creds credentials.TransportCredentials, serverName string) string {
	t.Helper()

	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	clientConn, serverConn := net.Pipe()
	defer func() {
		_ = clientConn.Close()
		_ = serverConn.Close()
	}()
	result := make(chan string, 1)
	go func() {
		server := tls.Server(serverConn, config)
		if err := server.HandshakeContext(ctx); err != nil {
			t.Errorf("TLS server handshake: %v", err)
			result <- ""

			return
		}

		result <- server.ConnectionState().PeerCertificates[0].Subject.CommonName
	}()

	if _, _, err := creds.ClientHandshake(ctx, serverName, clientConn); err != nil {
		t.Fatalf("TLS client handshake: %v", err)
	}

	return <-result
}
