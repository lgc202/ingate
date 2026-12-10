package handler

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"

	kratoserrors "github.com/go-kratos/kratos/v3/errors"
	kratoshttp "github.com/go-kratos/kratos/v3/transport/http"

	"github.com/lgc202/ingate/internal/aiproxy/errno"
	"github.com/lgc202/ingate/internal/aiproxy/pkg/mcpprotocol"
	"github.com/lgc202/ingate/internal/aiproxy/service/mcpproxy"
	"github.com/lgc202/ingate/internal/pkg/aidataplane"
)

// MCPProxyHandler 读取 MCP 请求并调用完整 Service 用例，将上游响应流式写回客户端。
// 本 Handler 在受保护入口上校验方法、Origin 与现代协议信封，不重建业务请求。
type MCPProxyHandler struct {
	service             *mcpproxy.Service
	maxRequestBodyBytes int64
	logger              *slog.Logger
}

// NewMCPProxy 保存已构造的 MCP 用例和已校验的请求体字节上限，不设置猜测性的默认值。
// 请求错误与流写回使用注入的组件 Logger，不修改或依赖全局 Logger。
func NewMCPProxy(
	service *mcpproxy.Service,
	maxRequestBodyBytes int64,
	logger *slog.Logger,
) *MCPProxyHandler {
	return &MCPProxyHandler{service: service, maxRequestBodyBytes: maxRequestBodyBytes, logger: logger}
}

// Forward 使用 Kratos 原生 HTTP Handler 签名，保留普通响应和流式响应的写入接口。
// 入站适配层须先设置可信入口；校验与转发失败在写出错误响应后返回 nil，不交给 Kratos 再编码。
func (h *MCPProxyHandler) Forward(ctx kratoshttp.Context) error {
	// Pass the context from the Kratos middleware chain through to the service.
	process := ctx.Middleware(func(requestContext context.Context, _ any) (any, error) {
		return nil, h.forwardRequest(requestContext, ctx.Response(), ctx.Request())
	})
	_, err := process(ctx, nil)
	if err != nil {
		WriteMCPTransportError(ctx, ctx.Response(), err, nil)
	}

	return nil
}

// WriteMCPTransportError encodes a public entry or service error and records its status.
func WriteMCPTransportError(ctx context.Context, w http.ResponseWriter, err error, id json.RawMessage) {
	public, ok := errors.AsType[*kratoserrors.Error](err)
	if !ok {
		public = errno.ErrInternal
	}

	status := int(public.Code)
	if status == http.StatusUnauthorized {
		w.Header().Set("WWW-Authenticate", "Bearer")
	}

	if record := MCPRequestLogFromContext(ctx); record != nil {
		record.StatusCode = status
		record.Reason = public.Reason
	}

	code := mcpprotocol.CodeInvalidRequest
	if status >= http.StatusInternalServerError {
		code = mcpprotocol.CodeInternalError
	}

	mcpprotocol.WriteError(w, status, code, public.Message, id, nil)
}

func (h *MCPProxyHandler) forwardRequest(
	ctx context.Context,
	response http.ResponseWriter,
	request *http.Request,
) error {
	entry, ok := entryFromContext(ctx)
	if !ok {
		return errno.ErrMCPEntryUnavailable
	}

	record := MCPRequestLogFromContext(ctx)
	if !sameOriginMCP(request) {
		if record != nil {
			record.StatusCode = http.StatusForbidden
			record.Reason = "MCP_ORIGIN_FORBIDDEN"
		}

		mcpprotocol.WriteError(response, http.StatusForbidden, mcpprotocol.CodeInvalidRequest, "MCP origin is not allowed", nil, nil)

		return nil
	}

	if request.Method != http.MethodPost {
		if record != nil {
			record.StatusCode = http.StatusMethodNotAllowed
			record.Reason = "MCP_METHOD_NOT_ALLOWED"
		}

		response.Header().Set("Allow", http.MethodPost)
		mcpprotocol.WriteError(response, http.StatusMethodNotAllowed, mcpprotocol.CodeInvalidRequest, "MCP entry only accepts POST", nil, nil)

		return nil
	}

	if !identityEncoding(request.Header) {
		return errno.ErrMCPEncodingUnsupported
	}

	body, err := io.ReadAll(http.MaxBytesReader(response, request.Body, h.maxRequestBodyBytes))
	if err != nil {
		if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
			return errno.ErrMCPRequestTooLarge.WithCause(err)
		}

		if err := ctx.Err(); err != nil {
			return toMCPTransportError(err)
		}

		return errno.ErrMCPRequestReadFailed.WithCause(err)
	}

	upstream, route, err := h.service.Forward(ctx, mcpproxy.RequestParams{
		ListenerPort: entry.port,
		HostName:     entry.hostName,
		Method:       request.Method,
		Path:         request.URL.EscapedPath(),
		Header:       request.Header,
		Body:         body,
	})
	if record != nil {
		record.ResolvedRoute = route
	}

	if err != nil {
		if protocolErr, ok := errors.AsType[*mcpprotocol.Error](err); ok {
			status := http.StatusBadRequest
			switch protocolErr.Code {
			case mcpprotocol.CodeMethodNotFound, mcpprotocol.CodeInvalidParams:
				status = http.StatusOK
			}

			if record != nil {
				record.StatusCode = status
				record.Reason = mcpProtocolErrorReason(protocolErr.Code)
			}

			mcpprotocol.WriteError(response, status, protocolErr.Code, protocolErr.Message, protocolErr.ID, protocolErr.Data)

			return nil
		}

		WriteMCPTransportError(ctx, response, toMCPTransportError(err), route.RequestID)

		return nil
	}

	if record != nil {
		record.StatusCode = upstream.StatusCode
	}

	if err := writeUpstreamResponse(ctx, response, upstream, h.logger); err != nil {
		// Server 记录中断结果；net/http 负责终止已经开始的响应。
		panic(http.ErrAbortHandler)
	}

	return nil
}

// sameOriginMCP 校验 Origin 与可信外部入口同源。可信 authority 只有 Envoy 已匹配的请求 Host；
// scheme 由 Envoy 写入受保护的 Unix 入口。不采信客户端 Forwarded/X-Forwarded-*。
// 未使用 net/http.CrossOriginProtection：它跳过 safe
// 方法、忽略 scheme，也不规范化默认端口与大小写，不满足本入口的完整来源校验。
func sameOriginMCP(request *http.Request) bool {
	origins := request.Header.Values("Origin")
	if len(origins) == 0 {
		return true
	}

	if len(origins) != 1 {
		return false
	}

	parsed, err := url.Parse(origins[0])
	if err != nil {
		return false
	}

	scheme := "http"
	if request.Header.Get(aidataplane.EntrySchemeHeader) == "https" {
		scheme = "https"
	}

	if parsed.Scheme != scheme || parsed.Host == "" || parsed.User != nil ||
		parsed.Path != "" || parsed.RawQuery != "" || parsed.ForceQuery || strings.Contains(origins[0], "#") {
		return false
	}

	return sameAuthority(scheme, parsed.Host, request.Host)
}

func sameAuthority(scheme, origin, authority string) bool {
	originHost, originPort, originOK := httpAuthority(scheme, origin)
	entryHost, entryPort, entryOK := httpAuthority(scheme, authority)

	return originOK && entryOK && originHost == entryHost && originPort == entryPort
}

// httpAuthority 只接受合法 HTTP authority，补齐默认端口并规范化 IP 字面量。
// net/url 负责方括号与端口语法；不从 Forwarded 等客户端字段猜测外部入口。
func httpAuthority(scheme, authority string) (string, uint64, bool) {
	parsed, err := url.Parse(scheme + "://" + authority)
	if err != nil || parsed.Host != authority || parsed.User != nil || parsed.Hostname() == "" {
		return "", 0, false
	}

	host := strings.ToLower(parsed.Hostname())
	if strings.HasPrefix(authority, "[") || strings.ContainsAny(host, " :/\\?#@%") {
		if ip, err := netip.ParseAddr(host); err == nil && ip.Zone() == "" && strings.HasPrefix(authority, "[") {
			host = ip.String()
		} else {
			return "", 0, false
		}
	}

	port := uint64(80)
	if scheme == "https" {
		port = 443
	}

	if parsed.Port() != "" {
		port, err = strconv.ParseUint(parsed.Port(), 10, 16)
		if err != nil || port == 0 {
			return "", 0, false
		}
	} else if strings.HasSuffix(authority, ":") {
		return "", 0, false
	}

	return host, port, true
}

func toMCPTransportError(err error) error {
	switch {
	case errors.Is(err, mcpproxy.ErrUnauthorized):
		return errno.ErrMCPUnauthorized.WithCause(err)
	case errors.Is(err, mcpproxy.ErrForbidden):
		return errno.ErrMCPForbidden.WithCause(err)
	case errors.Is(err, mcpproxy.ErrRouteNotFound):
		return errno.ErrMCPRouteNotFound.WithCause(err)
	case errors.Is(err, mcpproxy.ErrUnavailable):
		return errno.ErrMCPUnavailable.WithCause(err)
	case errors.Is(err, context.Canceled):
		return errno.ErrRequestCanceled.WithCause(err)
	case errors.Is(err, context.DeadlineExceeded):
		return errno.ErrDeadlineExceeded.WithCause(err)
	case errors.Is(err, mcpproxy.ErrForwardFailed):
		return errno.ErrMCPForwardFailed.WithCause(err)
	default:
		return errno.ErrInternal.WithCause(err)
	}
}

func mcpProtocolErrorReason(code int) string {
	switch code {
	case mcpprotocol.CodeParseError:
		return "MCP_PARSE_ERROR"
	case mcpprotocol.CodeHeaderMismatch:
		return "MCP_HEADER_MISMATCH"
	case mcpprotocol.CodeUnsupportedProtocolVersion:
		return "MCP_UNSUPPORTED_PROTOCOL_VERSION"
	case mcpprotocol.CodeMethodNotFound:
		return "MCP_METHOD_NOT_FOUND"
	case mcpprotocol.CodeInvalidParams:
		return "MCP_INVALID_PARAMS"
	case mcpprotocol.CodeInternalError:
		return "MCP_INTERNAL_ERROR"
	default:
		return "MCP_INVALID_REQUEST"
	}
}
