// Package mcpproxy 编排 MCP Streamable HTTP 请求的入口解析、精确路径选择及 Envoy 出站调用。
// 本包按路由聚合带前缀的工具目录，并将调用发给对应的上游。
package mcpproxy

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/lgc202/ingate/internal/aiproxy/pkg/aiconfig"
	"github.com/lgc202/ingate/internal/aiproxy/pkg/mcpprotocol"
	"github.com/lgc202/ingate/internal/pkg/accesslog"
	"github.com/lgc202/ingate/internal/pkg/aidataplane"
)

var (
	// ErrRouteNotFound 表示可信入口没有匹配请求路径的 MCP 路由。
	ErrRouteNotFound = errors.New("MCP route not found")
	// ErrUnauthorized 表示命中路由要求有效的调用方密钥。
	ErrUnauthorized = errors.New("MCP consumer key unauthorized")
	// ErrForbidden 表示有效密钥的调用方无权访问命中的路由、方法或工具。
	ErrForbidden = errors.New("MCP consumer forbidden")
	// ErrUnavailable 表示尚无可用配置，或选中的后端不可用。
	ErrUnavailable = errors.New("MCP service unavailable")
	// ErrForwardFailed 表示调用 Envoy 出口失败，原因链保留网络或取消错误。
	ErrForwardFailed = errors.New("MCP forwarding failed")
)

// RequestParams 保存一次 MCP 转发的可信入口、原始 HTTP 方法和原始 Header。
// Body 在调用期间由调用方保持不变，读取大小限制由入站适配层负责。
type RequestParams struct {
	ListenerPort int32
	// HostName 是 Listener 下的完整编译标识，不是客户端的 Host Header。
	HostName string
	Method   string
	// Path 是入站 URL 的路径部分，用于精确匹配 MCPRoute；查询参数不参与选择。
	Path   string
	Header http.Header
	Body   []byte
}

// ResolvedRoute 保存本次 MCP 请求匹配的路由、调用方、后端和方法标识，供访问日志使用。
type ResolvedRoute struct {
	RouteName    string
	ConsumerName string
	BackendName  string
	MCPMethod    string
	MCPName      string
}

// Service 使用一次捕获的只读配置完成 MCP 转发，Client 只能连接受限 Envoy 出口。
type Service struct {
	loader *aiconfig.Loader
	client *http.Client
	logger *slog.Logger
}

// New 注入 Loader、组件 Logger 和 envoyclient.New 返回的原生 Client。
// Loader 生命周期及 Client 连接池清理由组件组合根负责。
func New(loader *aiconfig.Loader, client *http.Client, logger *slog.Logger) *Service {
	return &Service{loader: loader, client: client, logger: logger}
}

// Forward 按可信入口和请求路径匹配 MCPRoute，通过固定 Envoy 出口访问上游。
// 调用方须先确定可信入口；本方法不根据请求内容或客户端 Header 推断入口。
// 一次调用只捕获一份 Go 配置，按它校验工具调用、筛选或聚合目录。
// 失败返回 nil；已解析出的路由、调用方、后端或消息标识仍随结果返回供日志记录。
// 直接调用命中的工具目标不可用时拒绝，聚合目录仍可保留其他目标的结果。
// 成功交付响应 Body 的所有权，调用方须流式读取并关闭，不能将整个 SSE 缓存到内存。
// 取消传播到出站请求及响应读取；入站 Handler 只允许 POST。
func (s *Service) Forward(ctx context.Context, params RequestParams) (*http.Response, ResolvedRoute, error) {
	if err := ctx.Err(); err != nil {
		return nil, ResolvedRoute{}, err
	}

	config, loaded := s.loader.Capture()
	if !loaded {
		return nil, ResolvedRoute{}, ErrUnavailable
	}

	view, err := config.ResolveMCP(
		params.ListenerPort,
		params.HostName,
		params.Path,
		params.Header.Values("Authorization"),
		time.Now(),
	)
	if err != nil {
		route := ResolvedRoute{RouteName: view.RouteName, ConsumerName: view.ConsumerName}
		switch {
		case errors.Is(err, aiconfig.ErrConsumerUnauthorized):
			return nil, route, fmt.Errorf("%w: %w", ErrUnauthorized, err)
		case errors.Is(err, aiconfig.ErrConsumerForbidden):
			return nil, route, fmt.Errorf("%w: %w", ErrForbidden, err)
		case errors.Is(err, aiconfig.ErrMCPRouteNotFound):
			return nil, ResolvedRoute{}, fmt.Errorf("%w: %w", ErrRouteNotFound, err)
		default:
			return nil, route, err
		}
	}

	route := ResolvedRoute{
		RouteName:    view.RouteName,
		ConsumerName: view.ConsumerName,
	}

	message, err := mcpprotocol.ParseMessage(params.Header, params.Body)
	if err != nil {
		return nil, route, err
	}

	route.MCPMethod = message.Method
	route.MCPName = message.Name

	return s.handleMessage(ctx, params, view, message, route)
}

func (s *Service) forwardRequest(request *http.Request) (*http.Response, error) {
	response, err := s.client.Do(request)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrForwardFailed, err)
	}

	if response.StatusCode == http.StatusSwitchingProtocols {
		// MCP 没有请求协议升级；不能把上游双向连接当作普通正文交付。
		cause := errors.Join(errors.New("unexpected MCP protocol upgrade"), response.Body.Close())

		return nil, fmt.Errorf("%w: %w", ErrForwardFailed, cause)
	}

	return response, nil
}

// newMCPRequest 只使用已选上游路径构造出站请求，不采用客户端 URL、查询参数或入站 Host。
func newMCPRequest(ctx context.Context, params RequestParams, backend aiconfig.MCPTarget) (*http.Request, error) {
	request, err := http.NewRequestWithContext(
		ctx,
		params.Method,
		"http://ingate-ai-egress"+backend.BackendPath,
		bytes.NewReader(params.Body),
	)
	if err != nil {
		return nil, fmt.Errorf("build MCP request: %w", err)
	}

	request.GetBody = nil
	request.Header = forwardableMCPHeaders(params.Header)
	request.Header.Set(aidataplane.TargetHeader, backend.TargetName)
	backend.ApplyAuthentication(request.Header)

	return request, nil
}

// forwardableMCPHeaders 复制端到端请求字段，移除逐跳字段、客户端凭据和内部路由字段。
// 不继承入站 Host、分帧、Trailer 或 Envoy 控制 Header；目标 Header 由调用方重写。
// 保留 Origin、MCP 协议 Header 与未知扩展 Header，交由后端按所选版本解释。
func forwardableMCPHeaders(source http.Header) http.Header {
	headers := source.Clone()
	// 不允许客户端通过 Envoy 控制字段影响固定出口的重试、超时或路由。
	for name := range headers {
		lower := strings.ToLower(name)
		if strings.HasPrefix(lower, "x-envoy-") || strings.HasPrefix(lower, "x-forwarded-") || lower == "forwarded" {
			delete(headers, name)
		}
	}

	for _, connection := range source.Values("Connection") {
		for name := range strings.SplitSeq(connection, ",") {
			headers.Del(strings.TrimSpace(name))
		}
	}

	for _, name := range []string{
		"Connection", "Proxy-Connection", "Keep-Alive", "Proxy-Authenticate",
		"Proxy-Authorization", "Te", "Trailer", "Transfer-Encoding", "Upgrade",
		"Content-Length", "Host", "Authorization", "Cookie",
		aidataplane.ListenerPortHeader, aidataplane.HostNameHeader, aidataplane.EntryProtocolHeader, aidataplane.TargetHeader,
		aidataplane.EntrySchemeHeader,
		accesslog.StartTimeHeader,
	} {
		headers.Del(name)
	}

	return headers
}
