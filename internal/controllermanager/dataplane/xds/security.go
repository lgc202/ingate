package xds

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

	aidataplanev1 "github.com/lgc202/ingate/api/aidataplane/v1"
)

// SecurityConfig 保存已通过启动契约校验的 ADS 证书路径与客户端授权名单。
// Clients 的 key 是明确的小写 DNS SAN，value 为 envoy 或 ai-proxy。
type SecurityConfig struct {
	CertificateFile string
	PrivateKeyFile  string
	ClientCAFile    string
	Clients         map[string]string
}

// Security 保存 TLS 证书加载策略和只读订阅授权名单。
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

// LoadSecurity 在启动时校验证书文件，并在握手时按文件元数据变化按需重载证书与客户端信任根；
// 轮换期间遇到瞬时读取或解析错误时回退到最近一次有效配置，避免阻断握手。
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

// authenticate 只在原生 OnDeltaStreamOpen 中执行一次，返回该流的只读角色集合。
func (s *Security) authenticate(ctx context.Context) (map[string]bool, error) {
	remote, ok := peer.FromContext(ctx)
	if !ok {
		return nil, status.Error(codes.Unauthenticated, "verified client certificate is required")
	}

	transport, ok := remote.AuthInfo.(credentials.TLSInfo)
	if !ok || len(transport.State.VerifiedChains) == 0 {
		return nil, status.Error(codes.Unauthenticated, "verified client certificate is required")
	}

	// TLS 已完成证书链、有效期和客户端用途验证。此处只从明确 DNS SAN 匹配授权名单。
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

func (c *callbacks) authorizeRequest(streamID int64, request *discoveryv3.DeltaDiscoveryRequest) error {
	if c.security == nil {
		if request.TypeUrl == resourcev3.SecretType {
			return status.Error(codes.PermissionDenied, "secret discovery requires mTLS")
		}

		return nil
	}

	// 原生 Delta ADS 在开流成功后才处理请求，关闭回调在请求循环退出后执行。
	c.mu.Lock()
	stream := c.streams[streamID]
	c.mu.Unlock()

	if stream == nil {
		return status.Error(codes.Unauthenticated, "discovery stream has no verified client identity")
	}

	roles := stream.roles

	// 角色集合在开流时冻结，关闭只删除状态映射，不修改已取得的只读集合。
	if request.Node != nil && request.Node.Cluster != sharedDataPlaneCluster {
		return status.Error(codes.PermissionDenied, "discovery data plane group is not permitted")
	}

	allowed := roles["envoy"] && supportedResourceType(request.TypeUrl) && request.TypeUrl != aidataplanev1.ResourceType
	if request.TypeUrl == aidataplanev1.ResourceType {
		allowed = roles["ai-proxy"]
	}

	if !allowed {
		return status.Error(codes.PermissionDenied, "discovery resource type is not permitted")
	}

	return nil
}
