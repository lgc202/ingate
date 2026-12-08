// Package mcpproxy 编排单后端 MCP Streamable HTTP 请求的入口解析、精确路径选择及 Envoy 出站调用。
// 本包按路由授权处理 MCP 消息并转发到上游，不终止协议会话或执行工具。
package mcpproxy

import (
	"bytes"
	"context"
	"errors"
	"fmt"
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
}

// New 注入已构造的 Loader 和 envoyclient.New 返回的原生 Client。
// 二者的运行、连接池清理及停止顺序由组件组合根负责。
func New(loader *aiconfig.Loader, client *http.Client) *Service {
	return &Service{loader: loader, client: client}
}

// Forward 用可信入口和请求路径选择单后端目标，再把原始 MCP 消息转发到固定 Envoy 出口。
// 调用方须先确定可信入口；本方法不根据请求内容或客户端 Header 推断入口。
// 一次调用只捕获一份 Go 配置，按它校验工具调用和筛选受保护的目录响应。
// 失败返回 nil；已解析出的路由、调用方、后端或消息标识仍随结果返回供日志记录。
// 已选后端不可用时拒绝，不尝试其他候选或普通 HTTP。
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

	backend, err := config.ResolveMCP(
		params.ListenerPort,
		params.HostName,
		params.Path,
		params.Header.Values("Authorization"),
		time.Now(),
	)
	if err != nil {
		route := ResolvedRoute{RouteName: backend.RouteName, ConsumerName: backend.ConsumerName}
		switch {
		case errors.Is(err, aiconfig.ErrConsumerUnauthorized):
			return nil, route, fmt.Errorf("%w: %w", ErrUnauthorized, err)
		case errors.Is(err, aiconfig.ErrConsumerForbidden):
			return nil, route, fmt.Errorf("%w: %w", ErrForbidden, err)
		case errors.Is(err, aiconfig.ErrMCPRouteNotFound):
			return nil, ResolvedRoute{}, fmt.Errorf("%w: %w", ErrRouteNotFound, err)
		case errors.Is(err, aiconfig.ErrMCPBackendUnavailable):
			return nil, route, fmt.Errorf("%w: %w", ErrUnavailable, err)
		default:
			return nil, route, err
		}
	}

	route := ResolvedRoute{
		RouteName:    backend.RouteName,
		ConsumerName: backend.ConsumerName,
		BackendName:  backend.NetworkBackendName,
	}

	message, err := mcpprotocol.ParseMessage(params.Header, params.Body)
	if err != nil {
		return nil, route, err
	}

	route.MCPMethod = message.Method
	route.MCPName = message.Name
	if backend.RestrictsTools() && !allowsMessage(backend, message) {
		return nil, route, ErrForbidden
	}

	request, err := newMCPRequest(ctx, params, backend)
	if err != nil {
		return nil, route, fmt.Errorf("%w: %w", ErrUnavailable, err)
	}

	filterCatalog := backend.RequiresConsumerKey() &&
		(message.Method == mcpprotocol.MethodListTools || message.Method == mcpprotocol.MethodDiscover)
	if filterCatalog {
		request.Header.Set("Accept-Encoding", "identity")
		request.Header.Set("Cache-Control", "no-store")
		for _, header := range []string{"If-None-Match", "If-Modified-Since", "Range", "If-Range"} {
			request.Header.Del(header)
		}
	}

	response, err := s.client.Do(request)
	if err != nil {
		return nil, route, fmt.Errorf("%w: %w", ErrForwardFailed, err)
	}

	if response.StatusCode == http.StatusSwitchingProtocols {
		// MCP 没有请求协议升级；不能把上游双向连接当作普通正文交付。
		cause := errors.Join(errors.New("unexpected MCP protocol upgrade"), response.Body.Close())
		return nil, route, fmt.Errorf("%w: %w", ErrForwardFailed, cause)
	}

	if filterCatalog {
		if err := mcpprotocol.FilterCatalogResponse(response, message.Method, backend.RestrictsTools(), backend.AllowsTool); err != nil {
			return nil, route, fmt.Errorf("%w: %w", ErrForwardFailed, errors.Join(err, response.Body.Close()))
		}
	}

	return response, route, nil
}

func allowsMessage(backend aiconfig.MCPBackend, message mcpprotocol.Message) bool {
	switch message.Method {
	case mcpprotocol.MethodDiscover, mcpprotocol.MethodListTools, "ping":
		return true
	case mcpprotocol.MethodCallTool:
		return backend.AllowsTool(message.Name)
	default:
		return false
	}
}

// newMCPRequest 只使用已选上游路径构造出站请求，不采用客户端 URL、查询参数或入站 Host。
func newMCPRequest(ctx context.Context, params RequestParams, backend aiconfig.MCPBackend) (*http.Request, error) {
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
