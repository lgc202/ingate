package egress

import (
	"context"
	"errors"
	"net"
	"net/http"
	"time"
)

const (
	defaultEgressDialTimeout = 5 * time.Second
	defaultEgressMaxConns    = 64
	defaultEgressIdleConns   = 64
	defaultEgressIdleTimeout = 90 * time.Second
)

// NewClient 构造经由 egress.sock 返回 Envoy 统一出向池的 H2C over UDS HTTP 客户端。
// 禁用环境代理、自动解压与 3xx 重定向，不设整体请求超时以免截断长 SSE 流。
func NewClient(socket string) *http.Client {
	dialer := &net.Dialer{Timeout: defaultEgressDialTimeout}

	var protocols http.Protocols
	protocols.SetUnencryptedHTTP2(true)

	transport := &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return dialer.DialContext(ctx, "unix", socket)
		},
		Protocols:           &protocols,
		DisableCompression:  true,
		MaxConnsPerHost:     defaultEgressMaxConns,
		MaxIdleConns:        defaultEgressIdleConns,
		MaxIdleConnsPerHost: defaultEgressIdleConns,
		IdleConnTimeout:     defaultEgressIdleTimeout,
	}

	return &http.Client{
		Transport: transport,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

// SanitizeUpstreamError 将底层连接或 Envoy 建连错误映射为白名单脱敏文案，严禁透传内部 Cluster 名或套接字路径。
func SanitizeUpstreamError(err error) string {
	switch {
	case err == nil:
		return ""
	case errors.Is(err, context.Canceled):
		return "request canceled"
	case errors.Is(err, context.DeadlineExceeded):
		return "upstream request timed out"
	default:
		return "upstream service temporarily unavailable"
	}
}
