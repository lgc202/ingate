package mcp

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/lgc202/ingate/internal/dataplane/ai/egress"
	"github.com/lgc202/ingate/internal/dataplane/snapshot"
	"github.com/lgc202/ingate/internal/pkg/gateway"
)

func (p *Proxy) callTool(
	ctx context.Context,
	r *http.Request,
	route snapshot.MCPRoute,
	msg message,
	record *requestLog,
) (*http.Response, error) {
	if !route.AllowsConsumerTool(msg.name) {
		return nil, errForbidden
	}

	prefix, upstreamTool, ok := strings.Cut(msg.name, "__")
	if !ok || upstreamTool == "" || len(msg.name) > maxExposedToolNameBytes {
		return nil, &protocolError{code: codeInvalidParams, message: "unknown MCP tool", id: msg.id}
	}

	target, ok := route.TargetForPrefix(prefix)
	if !ok || !target.AllowsUpstreamTool(upstreamTool) {
		return nil, &protocolError{code: codeInvalidParams, message: "unknown MCP tool", id: msg.id}
	}

	record.backendName = target.NetworkBackendName
	if target.Unavailable {
		return nil, errUnavailable
	}

	if err := p.checkRateLimit(ctx, route); err != nil {
		return nil, err
	}

	body, err := msg.rewriteToolCall(upstreamTool)
	if err != nil {
		return nil, errForwardFailed
	}

	outbound, err := newOutboundRequest(ctx, r.Method, r.Header, body, target)
	if err != nil {
		return nil, errUnavailable
	}

	outbound.Header.Set("Mcp-Name", encodeNameHeader(upstreamTool))
	outbound.Header.Set("Mcp-Method", methodCallTool)
	outbound.Header.Set("MCP-Protocol-Version", Version)
	outbound.Header.Del("Mcp-Session-Id")
	outbound.Header.Del("Last-Event-ID")
	response, err := p.client.Do(outbound)
	if err != nil {
		switch {
		case errors.Is(err, context.Canceled):
			return nil, errCanceled
		case errors.Is(err, context.DeadlineExceeded):
			return nil, errDeadlineExceeded
		default:
			return nil, errForwardFailed
		}
	}

	if response.StatusCode >= http.StatusInternalServerError {
		// 出口返回 5xx 时，仅拒绝本次命中的目标，不更改路由视图。
		_ = response.Body.Close()
		return nil, errUnavailable
	}

	return response, nil
}

// newOutboundRequest 只使用已选上游路径构造出站请求，不采用客户端 URL、查询参数或入站 Host。
func newOutboundRequest(
	ctx context.Context,
	method string,
	header http.Header,
	body []byte,
	target snapshot.MCPTarget,
) (*http.Request, error) {
	request, err := http.NewRequestWithContext(
		ctx,
		method,
		"http://ingate-ai-egress"+target.BackendPath,
		bytes.NewReader(body),
	)
	if err != nil {
		return nil, fmt.Errorf("build MCP request: %w", err)
	}

	request.Header = forwardableHeaders(header)
	request.Header.Set(gateway.TargetHeader, target.TargetName)
	target.ApplyAuthentication(request.Header)

	return request, nil
}

// forwardableHeaders 复制端到端请求字段，移除逐跳字段、客户端凭据和内部路由字段。
// 不继承入站 Host、分帧、Trailer 或 Envoy 控制 Header；目标 Header 由调用方重写。
// 保留 Origin、MCP 协议 Header 与未知扩展 Header，交由后端按所选版本解释。
func forwardableHeaders(source http.Header) http.Header {
	headers := egress.EndToEndHeaders(source)
	// 不允许客户端通过 Envoy 控制字段影响固定出口的重试、超时或路由。
	for name := range headers {
		lower := strings.ToLower(name)
		if strings.HasPrefix(lower, "x-envoy-") || strings.HasPrefix(lower, "x-forwarded-") || strings.HasPrefix(lower, "x-ingate-") || lower == "forwarded" {
			delete(headers, name)
		}
	}

	for _, name := range []string{
		"Content-Encoding", "Content-Length", "Host", "Authorization", "Cookie",
	} {
		headers.Del(name)
	}

	return headers
}
