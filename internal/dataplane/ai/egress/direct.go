package egress

import (
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"syscall"
	"time"
)

const (
	defaultDirectMaxConns          = 64
	defaultDirectFailureThreshold  = 5
	defaultDirectCircuitCooldown   = 30 * time.Second
	defaultDirectDialTimeout       = 5 * time.Second
	defaultDirectTLSHandshakeLimit = 5 * time.Second
)

var (
	// ErrDirectTargetForbidden 表示目标地址被 SSRF 防护拦截（内网/环回/链路本地地址禁止直连）。
	ErrDirectTargetForbidden = errors.New("direct egress target IP is forbidden")
	// ErrCircuitOpen 表示目标上游提供商的直连熔断器处于开启态，暂不放行请求。
	ErrCircuitOpen = errors.New("direct egress provider circuit breaker is open")

	defaultManagedProviderHosts = []string{
		"api.openai.com",
		"api.anthropic.com",
	}

	cgnatPrefix = netip.MustParsePrefix("100.64.0.0/10")
)

// DirectPoolConfig 配置可选的受管公有大模型提供商直连出向池（默认关闭，遵守四条安全红线）。
type DirectPoolConfig struct {
	Enabled          bool
	AllowedHosts     []string
	MaxConnsPerHost  int
	FailureThreshold int
	CircuitCooldown  time.Duration
}

// ManagedPool 为显式白名单内的受管大模型提供商维护物理隔离的直连客户端、SSRF 防护与熔断器。
// 任意自定义私有模型上游与全部 MCP 流量始终走 egress.sock，严禁进入直连池。
type ManagedPool struct {
	enabled    bool
	clients    map[string]*http.Client
	breakers   map[string]*providerBreaker
	allowHosts map[string]struct{}
}

type providerBreaker struct {
	mu               sync.Mutex
	failures         int
	failureThreshold int
	cooldown         time.Duration
	openUntil        time.Time
	now              func() time.Time
}

type circuitRoundTripper struct {
	base    http.RoundTripper
	breaker *providerBreaker
}

// NewManagedPool 构造受管提供商直连池；Enabled=false 时返回零副作用空池。
func NewManagedPool(cfg DirectPoolConfig) *ManagedPool {
	if !cfg.Enabled {
		return &ManagedPool{}
	}

	hosts := cfg.AllowedHosts
	if len(hosts) == 0 {
		hosts = defaultManagedProviderHosts
	}

	maxConns := cfg.MaxConnsPerHost
	if maxConns <= 0 {
		maxConns = defaultDirectMaxConns
	}

	threshold := cfg.FailureThreshold
	if threshold <= 0 {
		threshold = defaultDirectFailureThreshold
	}

	cooldown := cfg.CircuitCooldown
	if cooldown <= 0 {
		cooldown = defaultDirectCircuitCooldown
	}

	pool := &ManagedPool{
		enabled:    true,
		clients:    make(map[string]*http.Client, len(hosts)),
		breakers:   make(map[string]*providerBreaker, len(hosts)),
		allowHosts: make(map[string]struct{}, len(hosts)),
	}

	for _, rawHost := range hosts {
		host := normalizeHost(rawHost)
		if host == "" {
			continue
		}

		pool.allowHosts[host] = struct{}{}
		breaker := &providerBreaker{
			failureThreshold: threshold,
			cooldown:         cooldown,
			now:              time.Now,
		}
		pool.breakers[host] = breaker
		pool.clients[host] = newIsolatedDirectClient(maxConns, breaker)
	}

	return pool
}

// ClientForHost 仅当直连池启用且目标主机在显式受管白名单内时返回对应隔离客户端。
func (p *ManagedPool) ClientForHost(host string) (*http.Client, bool) {
	if p == nil || !p.enabled {
		return nil, false
	}

	h := normalizeHost(host)
	client, ok := p.clients[h]
	if !ok {
		return nil, false
	}

	return client, true
}

// IsAllowedHost 返回给定主机名是否允许进入直连出向池。
func (p *ManagedPool) IsAllowedHost(host string) bool {
	if p == nil || !p.enabled {
		return false
	}

	_, ok := p.allowHosts[normalizeHost(host)]

	return ok
}

// CloseIdleConnections 释放所有受管直连客户端的空闲连接池。
func (p *ManagedPool) CloseIdleConnections() {
	if p == nil {
		return
	}

	for _, c := range p.clients {
		c.CloseIdleConnections()
	}
}

func newIsolatedDirectClient(maxConns int, breaker *providerBreaker) *http.Client {
	dialer := &net.Dialer{
		Timeout:   defaultDirectDialTimeout,
		KeepAlive: 30 * time.Second,
		Control:   validatePublicDialAddr,
	}

	transport := &http.Transport{
		DialContext:         dialer.DialContext,
		ForceAttemptHTTP2:   true,
		TLSHandshakeTimeout: defaultDirectTLSHandshakeLimit,
		TLSClientConfig: &tls.Config{
			MinVersion: tls.VersionTLS12,
		},
		DisableCompression:  true,
		MaxConnsPerHost:     maxConns,
		MaxIdleConns:        maxConns,
		MaxIdleConnsPerHost: maxConns,
		IdleConnTimeout:     defaultEgressIdleTimeout,
	}

	return &http.Client{
		Transport: &circuitRoundTripper{
			base:    transport,
			breaker: breaker,
		},
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

func (rt *circuitRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	if !rt.breaker.Allow() {
		return nil, ErrCircuitOpen
	}

	resp, err := rt.base.RoundTrip(req)
	if err != nil {
		rt.breaker.RecordFailure()

		return nil, err
	}

	if resp.StatusCode >= http.StatusInternalServerError {
		rt.breaker.RecordFailure()
	} else {
		rt.breaker.RecordSuccess()
	}

	return resp, nil
}

func (b *providerBreaker) Allow() bool {
	b.mu.Lock()
	defer b.mu.Unlock()

	if b.openUntil.IsZero() {
		return true
	}

	if b.now().After(b.openUntil) {
		b.openUntil = time.Time{}
		b.failures = 0

		return true
	}

	return false
}

func (b *providerBreaker) RecordFailure() {
	b.mu.Lock()
	defer b.mu.Unlock()

	b.failures++
	if b.failures >= b.failureThreshold {
		b.openUntil = b.now().Add(b.cooldown)
	}
}

func (b *providerBreaker) RecordSuccess() {
	b.mu.Lock()
	defer b.mu.Unlock()

	b.failures = 0
	b.openUntil = time.Time{}
}

// validatePublicDialAddr 在建连系统调用阶段拦截环回、链路本地、私网与 CGNAT 地址，防 SSRF 与 DNS Rebinding。
func validatePublicDialAddr(_ string, address string, _ syscall.RawConn) error {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return fmt.Errorf("%w: invalid address %q", ErrDirectTargetForbidden, address)
	}

	addr, err := netip.ParseAddr(host)
	if err != nil {
		return fmt.Errorf("%w: non-ip address %q", ErrDirectTargetForbidden, host)
	}

	if isBlockedDirectAddr(addr.Unmap()) {
		return fmt.Errorf("%w: %s", ErrDirectTargetForbidden, addr.String())
	}

	return nil
}

func isBlockedDirectAddr(addr netip.Addr) bool {
	return !addr.IsValid() ||
		addr.IsLoopback() ||
		addr.IsPrivate() ||
		addr.IsLinkLocalUnicast() ||
		addr.IsLinkLocalMulticast() ||
		addr.IsMulticast() ||
		addr.IsUnspecified() ||
		cgnatPrefix.Contains(addr)
}

func normalizeHost(raw string) string {
	trimmed := strings.ToLower(strings.TrimSpace(raw))
	if h, _, err := net.SplitHostPort(trimmed); err == nil {
		return h
	}

	return trimmed
}
