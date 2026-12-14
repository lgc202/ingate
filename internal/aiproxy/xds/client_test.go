package xds

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"errors"
	"io"
	"log/slog"
	"maps"
	"net"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	discoveryv3 "github.com/envoyproxy/go-control-plane/envoy/service/discovery/v3"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/test/bufconn"

	aidataplanev1 "github.com/lgc202/ingate/api/aidataplane/v1"
	"github.com/lgc202/ingate/internal/aiproxy/conf"
	"github.com/lgc202/ingate/internal/pkg/aidataplane"
	"github.com/lgc202/ingate/internal/pkg/testcert"
)

type discoveryTLSADS struct {
	discoveryv3.UnimplementedAggregatedDiscoveryServiceServer
	accepted chan *discoveryv3.DeltaDiscoveryRequest
}

type scriptedADS struct {
	discoveryv3.UnimplementedAggregatedDiscoveryServiceServer
	run func(discoveryv3.AggregatedDiscoveryService_DeltaAggregatedResourcesServer) error
}

// feedbackClient 只截取客户端提交给 gRPC 的消息，不把 Send 成功冒充远端必然收到。
type feedbackClient struct {
	discoveryv3.AggregatedDiscoveryServiceClient
	stream *feedbackStream
}

type feedbackStream struct {
	grpc.ClientStream
	responses []*discoveryv3.DeltaDiscoveryResponse
	feedback  []*discoveryv3.DeltaDiscoveryRequest
}

func TestDialUsesMutualTLS(t *testing.T) {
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
	client, err := Dial(config, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatalf("Dial(mTLS): %v", err)
	}

	t.Cleanup(func() {
		if err := client.Close(); err != nil {
			t.Errorf("close discovery connection: %v", err)
		}
	})
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	var worker sync.WaitGroup
	worker.Go(func() {
		if err := client.Run(ctx); err != nil && !errors.Is(err, context.Canceled) {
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

	if _, loaded := client.Snapshot(); !loaded {
		t.Error("configuration loader has no accepted view after ACK")
	}
}

func TestDialRejectsMissingTLSCertificate(t *testing.T) {
	config := &conf.Discovery{
		Address:          "127.0.0.1:18000",
		NodeId:           "secure-ai-proxy",
		MaxResponseBytes: 1 << 20,
		Tls: &conf.DiscoveryTLS{
			CertificateFile: "missing-certificate",
			PrivateKeyFile:  "missing-key",
		},
	}

	_, err := Dial(config, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if !errors.Is(err, os.ErrNotExist) {
		t.Errorf("Dial(missing TLS certificate) error = %v, want original NotExist", err)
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

func TestDeltaStreamSubmitsNACKBeforeReconnect(t *testing.T) {
	entry, rule := testResources()
	bad := testBatch(t)
	bad.Nonce = "bad-batch"
	bad.RemovedResources = []string{entry.Name}
	stream := &feedbackStream{responses: []*discoveryv3.DeltaDiscoveryResponse{testBatch(t, entry, rule), bad}}
	loader := NewClient(&feedbackClient{stream: stream}, "test", slog.Default())

	accepted, err := loader.runStream(t.Context())

	if !accepted || err == nil || len(stream.feedback) != 3 {
		t.Fatalf("runStream(bad second batch) = (%t, %v), feedback count %d, want subscribe, ACK, NACK and reconnect failure", accepted, err, len(stream.feedback))
	}

	nack := stream.feedback[2]
	if nack.ResponseNonce != bad.Nonce || nack.ErrorDetail == nil || nack.ErrorDetail.Code == 0 || len(nack.InitialResourceVersions) != 0 {
		t.Errorf("submitted NACK = %v, want rejected nonce and error without new accepted versions", nack)
	}
}

func TestDeltaStreamAppliesBeforeACKAndNACKKeepsAcceptedVersions(t *testing.T) {
	entry, rule := testResources()
	initial := testBatch(t, entry, rule)
	initial.Nonce = "accepted"
	bad := testBatch(t)
	bad.Nonce, bad.RemovedResources = "rejected", []string{entry.Name}
	resumed := testBatch(t)
	versions := make(map[string]string)
	for _, resource := range initial.Resources {
		versions[resource.Name] = resource.Version
	}

	var attempts atomic.Int32
	var loader *Client
	client := newScriptedADSClient(t, func(stream discoveryv3.AggregatedDiscoveryService_DeltaAggregatedResourcesServer) error {
		request, err := stream.Recv()
		if err != nil {
			return err
		}

		if request.TypeUrl != aidataplanev1.ResourceType || request.GetNode().GetCluster() != aidataplanev1.SharedDataPlaneCluster ||
			request.GetNode().GetId() != "test-node" || len(request.ResourceNamesSubscribe) != 1 || request.ResourceNamesSubscribe[0] != "*" || request.ResponseNonce != "" {
			t.Errorf("initial Delta request = %v, want scoped wildcard subscription with node and no inherited nonce", request)
		}

		if attempts.Add(1) == 1 {
			if len(request.InitialResourceVersions) != 0 {
				t.Error("first subscription carried unaccepted versions")
			}

			if err := stream.Send(initial); err != nil {
				return err
			}

			ack, err := stream.Recv()
			if err != nil {
				return err
			}

			view, loaded := loader.Snapshot()
			if !loaded {
				t.Error("received ACK before publishing a complete runtime view")
				return errors.New("missing runtime view")
			}

			if ack.ResponseNonce != initial.Nonce || ack.ErrorDetail != nil || len(ack.InitialResourceVersions) != 0 {
				t.Errorf("ACK = %v, want matching nonce without error or initial versions", ack)
			}

			if _, err := view.ResolveModel(aidataplane.Entry{Port: 8080, HostName: "host"}, "coding", ConsumerCredentials{}, time.Now()); err != nil {
				t.Errorf("ResolveModel(before ACK) error = %v", err)
			}

			if err := stream.Send(bad); err != nil {
				return err
			}

			nack, err := stream.Recv()
			if err != nil {
				return err
			}

			if nack.ResponseNonce != bad.Nonce || nack.ErrorDetail == nil || nack.ErrorDetail.Code == 0 {
				t.Errorf("NACK = %v, want rejected nonce and an error code", nack)
			}

			if current, loaded := loader.Snapshot(); !loaded || current != view {
				t.Error("NACK changed the active runtime view")
			}

			return nil
		}

		if !maps.Equal(request.InitialResourceVersions, versions) {
			t.Errorf("reconnect versions = %v, want last accepted %v", request.InitialResourceVersions, versions)
		}

		if err := stream.Send(resumed); err != nil {
			return err
		}

		_, err = stream.Recv()

		return err
	})
	loader = NewClient(client, "test-node", slog.New(slog.NewTextHandler(io.Discard, nil)))
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()

	accepted, err := loader.runStream(ctx)
	if !accepted || err == nil {
		t.Fatalf("runStream(rejected second batch) = (%t, %v), want prior accepted state and failure", accepted, err)
	}

	accepted, err = loader.runStream(ctx)
	if !accepted || !errors.Is(err, io.EOF) {
		t.Errorf("runStream(known-version resume) = (%t, %v), want valid empty difference followed by EOF", accepted, err)
	}
}

func TestClientRetriesWithBackoffAndStops(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var attempts atomic.Int32
		client := newScriptedADSClient(t, func(stream discoveryv3.AggregatedDiscoveryService_DeltaAggregatedResourcesServer) error {
			if _, err := stream.Recv(); err != nil {
				return err
			}

			attempts.Add(1)

			return nil
		})
		loader := NewClient(client, "test-node", slog.New(slog.NewTextHandler(io.Discard, nil)))
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan error, 1)
		go func() { done <- loader.Run(ctx) }()
		synctest.Wait()
		if got := attempts.Load(); got != 1 {
			t.Fatalf("Run(immediate failure) attempts = %d, want one before backoff", got)
		}

		time.Sleep(2 * time.Second)
		synctest.Wait()
		if got := attempts.Load(); got < 2 || got > 3 {
			t.Errorf("Run(after backoff) attempts = %d, want bounded retries", got)
		}

		cancel()
		if err := <-done; !errors.Is(err, context.Canceled) {
			t.Errorf("Run(cancelled) error = %v, want context.Canceled", err)
		}

		if err := loader.Run(t.Context()); err == nil {
			t.Error("Run(second invocation) error = nil, want single-use failure")
		}
	})
}

func TestClientKeepsConfigurationAcrossDisconnectAndClearsOnStop(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		entry, rule := testResources()
		initial := testBatch(t, entry, rule)
		var attempts atomic.Int32
		client := newScriptedADSClient(t, func(stream discoveryv3.AggregatedDiscoveryService_DeltaAggregatedResourcesServer) error {
			if _, err := stream.Recv(); err != nil {
				return err
			}

			if attempts.Add(1) == 1 {
				if err := stream.Send(initial); err != nil {
					return err
				}

				_, err := stream.Recv()

				return err
			}

			<-stream.Context().Done()

			return stream.Context().Err()
		})
		loader := NewClient(client, "test-node", slog.New(slog.NewTextHandler(io.Discard, nil)))
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan error, 1)
		go func() { done <- loader.Run(ctx) }()
		synctest.Wait()
		previous, loaded := loader.Snapshot()
		if !loaded {
			t.Fatal("Snapshot(after first response) has no configuration")
		}

		time.Sleep(2 * time.Second)
		synctest.Wait()
		if current, loaded := loader.Snapshot(); !loaded || current != previous || attempts.Load() != 2 {
			t.Error("disconnect/reconnect discarded the last valid view or did not reconnect")
		}

		cancel()
		if err := <-done; !errors.Is(err, context.Canceled) {
			t.Errorf("Run(cancelled open stream) error = %v", err)
		}

		if _, loaded := loader.Snapshot(); loaded || len(loader.resources) != 0 {
			t.Error("Run(stop) retained the current pointer or owned resources")
		}

		if _, err := previous.ResolveModel(aidataplane.Entry{Port: 8080, HostName: "host"}, "coding", ConsumerCredentials{}, time.Now()); err != nil {
			t.Errorf("ResolveModel(captured before stop) error = %v, want immutable retained view", err)
		}
	})
}

func TestClientRunRejectsCancelledContextWithoutDial(t *testing.T) {
	loader := NewClient(nil, "test", slog.Default())
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	if err := loader.Run(ctx); !errors.Is(err, context.Canceled) {
		t.Errorf("Run(cancelled before subscription) error = %v, want context.Canceled", err)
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

func (s *scriptedADS) DeltaAggregatedResources(stream discoveryv3.AggregatedDiscoveryService_DeltaAggregatedResourcesServer) error {
	return s.run(stream)
}

func (c *feedbackClient) DeltaAggregatedResources(context.Context, ...grpc.CallOption) (discoveryv3.AggregatedDiscoveryService_DeltaAggregatedResourcesClient, error) {
	return c.stream, nil
}

func (s *feedbackStream) Send(request *discoveryv3.DeltaDiscoveryRequest) error {
	s.feedback = append(s.feedback, request)

	return nil
}

func (s *feedbackStream) Recv() (*discoveryv3.DeltaDiscoveryResponse, error) {
	if len(s.responses) == 0 {
		return nil, io.EOF
	}

	response := s.responses[0]
	s.responses = s.responses[1:]

	return response, nil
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

func newScriptedADSClient(t *testing.T, run func(discoveryv3.AggregatedDiscoveryService_DeltaAggregatedResourcesServer) error) discoveryv3.AggregatedDiscoveryServiceClient {
	t.Helper()
	listener := bufconn.Listen(1 << 20)
	server := grpc.NewServer()
	discoveryv3.RegisterAggregatedDiscoveryServiceServer(server, &scriptedADS{run: run})
	var serving sync.WaitGroup
	serving.Go(func() {
		if err := server.Serve(listener); err != nil {
			t.Errorf("Serve(scripted ADS) error = %v", err)
		}
	})
	t.Cleanup(func() { server.Stop(); serving.Wait() })
	connection, err := grpc.NewClient("passthrough:///scripted-ads",
		grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) { return listener.DialContext(ctx) }),
	)
	if err != nil {
		t.Fatalf("NewClient(scripted ADS) error = %v", err)
	}

	t.Cleanup(func() {
		if err := connection.Close(); err != nil {
			t.Errorf("Close(scripted ADS) error = %v", err)
		}
	})

	return discoveryv3.NewAggregatedDiscoveryServiceClient(connection)
}
