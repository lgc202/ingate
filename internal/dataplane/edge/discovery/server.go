// Package discovery 实现数据面边缘节点代控制面执行的私网上游模型与 MCP 工具探测服务。
// 与热路径 edge-sync.sock 物理隔离，并强制执行并发信号量与 4 道 SSRF/Slowloris 防线。
package discovery

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"syscall"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	controlv1 "github.com/lgc202/ingate/internal/pkg/rpc/gen/control/v1"
)

const (
	defaultMaxInflight = 8
	dialTimeout        = 3 * time.Second
	tlsTimeout         = 3 * time.Second
	headerTimeout      = 3 * time.Second
	totalTimeout       = 5 * time.Second
	maxResponseBytes   = 1 << 20 // 1 MiB 防 Slowloris 与无限 Chunked 流。
)

// Options 配置边缘探测器的并发上限与管理员显式放行的私网段白名单。
type Options struct {
	MaxInflight         int
	AllowedPrivateCIDRs []netip.Prefix
}

// Server 实现 control.v1.ControlService 的 DiscoverModels 与 DiscoverTools 接口。
type Server struct {
	controlv1.UnimplementedControlServiceServer

	sem    chan struct{}
	client *http.Client
}

// NewServer 构造带 4 道 SSRF/Slowloris 防线与独立并发信号量的探测服务端。
func NewServer(opts Options) *Server {
	maxInflight := opts.MaxInflight
	if maxInflight <= 0 {
		maxInflight = defaultMaxInflight
	}

	allowlist := append([]netip.Prefix(nil), opts.AllowedPrivateCIDRs...)
	dialer := &net.Dialer{
		Timeout: dialTimeout,
		Control: func(_ string, address string, _ syscall.RawConn) error {
			return checkDialTargetIP(address, allowlist)
		},
	}

	transport := &http.Transport{
		DialContext:           dialer.DialContext,
		TLSHandshakeTimeout:   tlsTimeout,
		ResponseHeaderTimeout: headerTimeout,
		DisableKeepAlives:     true,
		TLSClientConfig:       &tls.Config{MinVersion: tls.VersionTLS12},
	}

	client := &http.Client{
		Transport: transport,
		Timeout:   totalTimeout,
		// 禁止任何自动重定向，防止经公网 302 跳转探测内网元数据地址。
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}

	return &Server{
		sem:    make(chan struct{}, maxInflight),
		client: client,
	}
}

// DiscoverModels 探测 OpenAI/Anthropic 兼容上游的 GET <prefix>/models 列表。
func (s *Server) DiscoverModels(ctx context.Context, req *controlv1.DiscoverModelsRequest) (*controlv1.DiscoverModelsResponse, error) {
	if req == nil || req.GetTarget() == nil {
		return nil, status.Error(codes.InvalidArgument, "target is required")
	}

	if err := s.acquire(ctx); err != nil {
		return nil, err
	}

	defer s.release()

	targetURL, err := buildTargetURL(req.GetTarget(), "/models")
	if err != nil {
		return nil, status.Errorf(codes.InvalidArgument, "invalid target: %v", err)
	}

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
	if err != nil {
		return nil, status.Errorf(codes.InvalidArgument, "build request: %v", err)
	}

	applyTargetHeaders(httpReq, req.GetTarget())

	resp, err := s.doRequest(httpReq, req.GetTarget().GetSni())
	if err != nil {
		return nil, status.Errorf(codes.Unavailable, "discover models request failed: %v", err)
	}

	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return nil, status.Errorf(codes.Unauthenticated, "upstream rejected credentials with status %d", resp.StatusCode)
	}

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, status.Errorf(codes.Unavailable, "upstream returned status %d", resp.StatusCode)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
	if err != nil {
		return nil, status.Errorf(codes.Unavailable, "read models response: %v", err)
	}

	if len(body) > maxResponseBytes {
		return nil, status.Error(codes.ResourceExhausted, "models response exceeds 1 MiB limit")
	}

	var parsed struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, status.Errorf(codes.InvalidArgument, "decode models response: %v", err)
	}

	models := make([]string, 0, len(parsed.Data))
	for _, item := range parsed.Data {
		if item.ID != "" {
			models = append(models, item.ID)
		}
	}

	return &controlv1.DiscoverModelsResponse{Models: models}, nil
}

// DiscoverTools 通过标准 JSON-RPC tools/list 探测上游 MCP 服务暴露的工具清单。
func (s *Server) DiscoverTools(ctx context.Context, req *controlv1.DiscoverToolsRequest) (*controlv1.DiscoverToolsResponse, error) {
	if req == nil || req.GetTarget() == nil {
		return nil, status.Error(codes.InvalidArgument, "target is required")
	}

	if err := s.acquire(ctx); err != nil {
		return nil, err
	}

	defer s.release()

	targetURL, err := buildTargetURL(req.GetTarget(), "")
	if err != nil {
		return nil, status.Errorf(codes.InvalidArgument, "invalid target: %v", err)
	}

	payload := []byte(`{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}`)
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, targetURL, bytes.NewReader(payload))
	if err != nil {
		return nil, status.Errorf(codes.InvalidArgument, "build request: %v", err)
	}

	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Accept", "application/json")
	applyTargetHeaders(httpReq, req.GetTarget())

	resp, err := s.doRequest(httpReq, req.GetTarget().GetSni())
	if err != nil {
		return nil, status.Errorf(codes.Unavailable, "discover MCP tools request failed: %v", err)
	}

	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return nil, status.Errorf(codes.Unauthenticated, "upstream rejected credentials with status %d", resp.StatusCode)
	}

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, status.Errorf(codes.Unavailable, "upstream returned status %d", resp.StatusCode)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
	if err != nil {
		return nil, status.Errorf(codes.Unavailable, "read MCP tools response: %v", err)
	}

	if len(body) > maxResponseBytes {
		return nil, status.Error(codes.ResourceExhausted, "MCP tools response exceeds 1 MiB limit")
	}

	var parsed struct {
		Result struct {
			Tools []struct {
				Name        string `json:"name"`
				Description string `json:"description"`
			} `json:"tools"`
		} `json:"result"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, status.Errorf(codes.InvalidArgument, "decode MCP tools response: %v", err)
	}

	tools := make([]*controlv1.DiscoveredTool, 0, len(parsed.Result.Tools))
	for _, t := range parsed.Result.Tools {
		if t.Name != "" {
			tools = append(tools, &controlv1.DiscoveredTool{Name: t.Name, Description: t.Description})
		}
	}

	return &controlv1.DiscoverToolsResponse{Tools: tools}, nil
}

func (s *Server) acquire(ctx context.Context) error {
	select {
	case s.sem <- struct{}{}:
		return nil
	case <-ctx.Done():
		return status.FromContextError(ctx.Err()).Err()
	default:
		return status.Error(codes.ResourceExhausted, "discovery concurrency limit reached")
	}
}

func (s *Server) release() {
	<-s.sem
}

func (s *Server) doRequest(req *http.Request, sni string) (*http.Response, error) {
	if sni == "" || req.URL.Scheme != "https" {
		return s.client.Do(req)
	}

	// 若目标显式指定了 SNI，克隆 Transport 并设置 TLS ServerName（保持原有防 SSRF Dialer）。
	baseTransport, ok := s.client.Transport.(*http.Transport)
	if !ok {
		return s.client.Do(req)
	}

	cloned := baseTransport.Clone()
	cloned.TLSClientConfig = &tls.Config{MinVersion: tls.VersionTLS12, ServerName: sni}
	defer cloned.CloseIdleConnections()

	client := *s.client
	client.Transport = cloned

	return client.Do(req)
}

func buildTargetURL(target *controlv1.UpstreamTarget, suffix string) (string, error) {
	scheme := strings.ToLower(strings.TrimSpace(target.GetScheme()))
	if scheme != "http" && scheme != "https" {
		return "", fmt.Errorf("unsupported scheme %q", scheme)
	}

	host := strings.TrimSpace(target.GetHost())
	if host == "" {
		return "", errors.New("host is required")
	}

	port := target.GetPort()
	if port <= 0 || port > 65535 {
		return "", fmt.Errorf("invalid port %d", port)
	}

	p := strings.TrimRight(target.GetPath(), "/")
	if suffix != "" {
		p += suffix
	}

	if p == "" {
		p = "/"
	}

	u := &url.URL{
		Scheme: scheme,
		Host:   net.JoinHostPort(host, strconv.Itoa(int(port))),
		Path:   p,
	}

	return u.String(), nil
}

func applyTargetHeaders(req *http.Request, target *controlv1.UpstreamTarget) {
	if h := strings.TrimSpace(target.GetAuthHeader()); h != "" && target.GetAuthValue() != "" {
		req.Header.Set(h, target.GetAuthValue())
	}
}

// checkDialTargetIP 在 DNS 解析完成、TCP 建连前强制拦截回环、链路本地（云元数据 169.254.0.0/16）及未放行私网段。
func checkDialTargetIP(address string, allowlist []netip.Prefix) error {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return fmt.Errorf("invalid resolved address %q: %w", address, err)
	}

	addr, err := netip.ParseAddr(host)
	if err != nil {
		return fmt.Errorf("parse resolved IP %q: %w", host, err)
	}

	addr = addr.Unmap()

	// 回环、未指定地址、多播与链路本地地址（含 169.254.169.254）永久禁止，不接受白名单豁免。
	if addr.IsLoopback() || addr.IsUnspecified() || addr.IsLinkLocalUnicast() || addr.IsLinkLocalMulticast() || addr.IsMulticast() {
		return fmt.Errorf("discovery target IP %s is forbidden (SSRF protection)", addr)
	}

	if addr.IsPrivate() {
		for _, prefix := range allowlist {
			if prefix.Contains(addr) {
				return nil
			}
		}

		return fmt.Errorf("discovery target private IP %s is not in allowed CIDRs", addr)
	}

	return nil
}
