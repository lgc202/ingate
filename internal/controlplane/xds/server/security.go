package server

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"maps"
	"os"
	"strings"
	"sync"
	"time"

	discoveryv3 "github.com/envoyproxy/go-control-plane/envoy/service/discovery/v3"
	resourcev3 "github.com/envoyproxy/go-control-plane/pkg/resource/v3"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/peer"
	"google.golang.org/grpc/status"

	"github.com/lgc202/ingate/internal/pkg/gateway"
)

const (
	// SharedDataPlaneCluster 是 Envoy 与数据面组件使用的默认逻辑集群标识。
	SharedDataPlaneCluster = "ingate-shared-data-plane"

	// RoleEnvoy 允许订阅 Envoy LDS/RDS/CDS/EDS/SDS。
	RoleEnvoy = "envoy"
	// RoleAI 允许订阅包含上游明文凭据的 AIResourceType。
	RoleAI = "ai"
	// RoleEdge 允许订阅零上游凭据的 EdgeResourceType 与控制心跳。
	RoleEdge = "edge"
	// RoleDataplane 标识单机 --role=all 合并节点，可同时订阅 AI 与 Edge 快照。
	RoleDataplane = "dataplane"
)

// SecurityConfig 保存 ADS/ControlService 的 mTLS 证书路径与客户端 DNS SAN 角色授权表。
type SecurityConfig struct {
	CertificateFile string
	PrivateKeyFile  string
	ClientCAFile    string
	Clients         map[string]string
}

// Security 管理支持热轮换的 mTLS 服务端凭据与只读角色授权表。
type Security struct {
	credentials credentials.TransportCredentials
	clients     map[string]string
}

type fileStamp struct {
	size    int64
	modTime time.Time
}

type tlsConfigCache struct {
	config SecurityConfig

	mu     sync.Mutex
	stamps [3]fileStamp
	cached *tls.Config
}

// LoadSecurity 启动时校验 mTLS 证书文件，并在握手时按文件变化按需热重载；
// 轮换期间遇到瞬时读取失败时回退到最近一次有效配置，避免阻断握手。
func LoadSecurity(config SecurityConfig) (*Security, error) {
	stamps, err := statSecurityFiles(config)
	if err != nil {
		return nil, err
	}

	initial, err := loadTLSConfig(config)
	if err != nil {
		return nil, err
	}

	cache := &tlsConfigCache{
		config: config,
		stamps: stamps,
		cached: initial,
	}
	base := initial.Clone()
	base.GetConfigForClient = func(*tls.ClientHelloInfo) (*tls.Config, error) {
		return cache.get(), nil
	}

	return &Security{
		credentials: credentials.NewTLS(base),
		clients:     maps.Clone(config.Clients),
	}, nil
}

// Credentials 返回供 gRPC Server 使用的 mTLS 传输凭据。
func (s *Security) Credentials() credentials.TransportCredentials {
	return s.credentials
}

func (s *Security) authenticate(ctx context.Context) (map[string]bool, error) {
	remote, ok := peer.FromContext(ctx)
	if !ok {
		return nil, status.Error(codes.Unauthenticated, "verified client certificate is required")
	}

	transport, ok := remote.AuthInfo.(credentials.TLSInfo)
	if !ok || len(transport.State.VerifiedChains) == 0 {
		return nil, status.Error(codes.Unauthenticated, "verified client certificate is required")
	}

	roles := make(map[string]bool)
	for _, dnsName := range transport.State.VerifiedChains[0][0].DNSNames {
		if role, exists := s.clients[strings.ToLower(dnsName)]; exists {
			roles[role] = true
		}
	}

	if len(roles) == 0 {
		return nil, status.Error(codes.PermissionDenied, "client certificate identity is not permitted")
	}

	return roles, nil
}

func (c *tlsConfigCache) get() *tls.Config {
	stamps, err := statSecurityFiles(c.config)
	if err != nil {
		c.mu.Lock()
		defer c.mu.Unlock()

		return c.cached
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	if stamps == c.stamps {
		return c.cached
	}

	reloaded, err := loadTLSConfig(c.config)
	if err != nil {
		return c.cached
	}

	c.stamps = stamps
	c.cached = reloaded

	return reloaded
}

func statSecurityFiles(config SecurityConfig) ([3]fileStamp, error) {
	paths := [3]string{config.CertificateFile, config.PrivateKeyFile, config.ClientCAFile}
	var stamps [3]fileStamp
	for i, path := range paths {
		info, err := os.Stat(path)
		if err != nil {
			return [3]fileStamp{}, fmt.Errorf("stat ADS TLS file %q: %w", path, err)
		}

		stamps[i] = fileStamp{size: info.Size(), modTime: info.ModTime()}
	}

	return stamps, nil
}

func loadTLSConfig(config SecurityConfig) (*tls.Config, error) {
	certificate, err := tls.LoadX509KeyPair(config.CertificateFile, config.PrivateKeyFile)
	if err != nil {
		return nil, fmt.Errorf("load ADS server certificate: %w", err)
	}

	ca, err := os.ReadFile(config.ClientCAFile)
	if err != nil {
		return nil, fmt.Errorf("read ADS client CA file: %w", err)
	}

	clientCAs := x509.NewCertPool()
	if !clientCAs.AppendCertsFromPEM(ca) {
		return nil, errors.New("ADS client CA file contains no certificates")
	}

	return &tls.Config{
		MinVersion:             tls.VersionTLS12,
		NextProtos:             []string{"h2"},
		Certificates:           []tls.Certificate{certificate},
		ClientCAs:              clientCAs,
		ClientAuth:             tls.RequireAndVerifyClientCert,
		SessionTicketsDisabled: true,
	}, nil
}

func authorizeDeltaRequest(security *Security, allowInsecureAI bool, roles map[string]bool, request *discoveryv3.DeltaDiscoveryRequest) error {
	if security == nil {
		if request.TypeUrl == resourcev3.SecretType {
			return status.Error(codes.PermissionDenied, "secret discovery requires mTLS")
		}

		if request.TypeUrl == gateway.AIResourceType && !allowInsecureAI {
			return status.Error(codes.PermissionDenied, "AI resource discovery containing upstream keys requires mTLS")
		}

		return nil
	}

	if roles == nil {
		return status.Error(codes.Unauthenticated, "discovery stream has no verified client identity")
	}

	if request.Node != nil && request.Node.Cluster != "" && request.Node.Cluster != SharedDataPlaneCluster {
		return status.Error(codes.PermissionDenied, "discovery data plane cluster is not permitted")
	}

	var allowed bool
	switch request.TypeUrl {
	case gateway.AIResourceType:
		allowed = roles[RoleAI] || roles[RoleDataplane]
	case gateway.EdgeResourceType:
		allowed = roles[RoleEdge] || roles[RoleDataplane]
	default:
		allowed = roles[RoleEnvoy] && supportedResourceType(request.TypeUrl)
	}

	if !allowed {
		return status.Error(codes.PermissionDenied, "discovery resource type is not permitted")
	}

	return nil
}
