package mcp

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"strings"

	"github.com/lgc202/ingate/internal/aiproxy/xds"
	"github.com/lgc202/ingate/internal/pkg/aidataplane"
)

type streamWriter struct {
	response   http.ResponseWriter
	controller *http.ResponseController
}

func (p *Proxy) callTool(
	ctx context.Context,
	r *http.Request,
	route xds.MCPRoute,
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

func (w streamWriter) Write(data []byte) (int, error) {
	n, err := w.response.Write(data)
	if err != nil {
		return n, err
	}

	return n, w.controller.Flush()
}

// newOutboundRequest 只使用已选上游路径构造出站请求，不采用客户端 URL、查询参数或入站 Host。
func newOutboundRequest(
	ctx context.Context,
	method string,
	header http.Header,
	body []byte,
	target xds.MCPTarget,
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
	request.Header.Set(aidataplane.TargetHeader, target.TargetName)
	target.ApplyAuthentication(request.Header)

	return request, nil
}

// forwardableHeaders 复制端到端请求字段，移除逐跳字段、客户端凭据和内部路由字段。
// 不继承入站 Host、分帧、Trailer 或 Envoy 控制 Header；目标 Header 由调用方重写。
// 保留 Origin、MCP 协议 Header 与未知扩展 Header，交由后端按所选版本解释。
func forwardableHeaders(source http.Header) http.Header {
	headers := endToEndHeaders(source)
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

func writeUpstreamResponse(
	ctx context.Context,
	response http.ResponseWriter,
	upstream *http.Response,
	logger *slog.Logger,
) error {
	defer func() {
		if err := upstream.Body.Close(); err != nil && ctx.Err() == nil {
			logger.WarnContext(ctx, "Failed to close upstream response body", "err", err)
		}
	}()

	headers := endToEndHeaders(upstream.Header)
	for name, values := range headers {
		for _, value := range values {
			response.Header().Add(name, value)
		}
	}

	trailers := endToEndHeaders(upstream.Trailer)
	for name := range trailers {
		response.Header().Add("Trailer", name)
	}

	response.WriteHeader(upstream.StatusCode)

	controller := http.NewResponseController(response)
	var destination io.Writer = response
	mediaType, _, mediaErr := mime.ParseMediaType(upstream.Header.Get("Content-Type"))
	if (mediaErr == nil && strings.EqualFold(mediaType, "text/event-stream")) || upstream.ContentLength < 0 {
		// 先交付响应头，即使上游尚未发送第一个事件也不会等待整条流结束。
		if err := controller.Flush(); err != nil {
			return err
		}

		destination = streamWriter{response: response, controller: controller}
	}

	if _, err := io.Copy(destination, upstream.Body); err != nil {
		return err
	}

	// Trailer 在读取到 EOF 后才完整；未提前声明的字段使用原生 TrailerPrefix。
	for name, values := range endToEndHeaders(upstream.Trailer) {
		key := name
		if _, announced := trailers[name]; !announced {
			key = http.TrailerPrefix + name
		}

		response.Header()[key] = values
	}

	return nil
}

func endToEndHeaders(source http.Header) http.Header {
	headers := source.Clone()
	for _, connection := range source.Values("Connection") {
		for name := range strings.SplitSeq(connection, ",") {
			headers.Del(strings.TrimSpace(name))
		}
	}

	for _, name := range [...]string{
		"Connection", "Proxy-Connection", "Keep-Alive", "Proxy-Authenticate",
		"Proxy-Authorization", "Te", "Trailer", "Transfer-Encoding", "Upgrade",
	} {
		headers.Del(name)
	}

	return headers
}
