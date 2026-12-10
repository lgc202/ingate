package aiproxy

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"log/slog"
	"os"

	discoveryv3 "github.com/envoyproxy/go-control-plane/envoy/service/discovery/v3"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/credentials/insecure"

	"github.com/lgc202/ingate/internal/aiproxy/conf"
	"github.com/lgc202/ingate/internal/aiproxy/pkg/aiconfig"
)

func newConfigLoader(config *conf.Discovery, logger *slog.Logger) (*aiconfig.Loader, func() error, error) {
	transport, err := discoveryCredentials(config.GetTls())
	if err != nil {
		return nil, nil, err
	}

	connection, err := grpc.NewClient("passthrough:///"+config.GetAddress(),
		grpc.WithTransportCredentials(transport),
		grpc.WithDefaultCallOptions(grpc.MaxCallRecvMsgSize(int(config.GetMaxResponseBytes()))),
	)
	if err != nil {
		return nil, nil, fmt.Errorf("create AI discovery connection: %w", err)
	}

	loader := aiconfig.NewLoader(discoveryv3.NewAggregatedDiscoveryServiceClient(connection), config.GetNodeId(), logger)

	return loader, connection.Close, nil
}

// discoveryCredentials validates TLS files on startup and reloads the client identity on each handshake.
func discoveryCredentials(config *conf.DiscoveryTLS) (credentials.TransportCredentials, error) {
	if config == nil {
		return insecure.NewCredentials(), nil
	}

	certFile, keyFile := config.GetCertificateFile(), config.GetPrivateKeyFile()
	if _, err := tls.LoadX509KeyPair(certFile, keyFile); err != nil {
		return nil, fmt.Errorf("load AI discovery client certificate: %w", err)
	}

	ca, err := os.ReadFile(config.GetCaFile())
	if err != nil {
		return nil, fmt.Errorf("read AI discovery CA file: %w", err)
	}

	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(ca) {
		return nil, errors.New("AI discovery CA file contains no certificates")
	}

	return credentials.NewTLS(&tls.Config{
		MinVersion: tls.VersionTLS12,
		ServerName: config.GetServerName(),
		RootCAs:    roots,
		GetClientCertificate: func(*tls.CertificateRequestInfo) (*tls.Certificate, error) {
			certificate, err := tls.LoadX509KeyPair(certFile, keyFile)
			if err != nil {
				return nil, fmt.Errorf("reload AI discovery client certificate: %w", err)
			}

			return &certificate, nil
		},
	}), nil
}
