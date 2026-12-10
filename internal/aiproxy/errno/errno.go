// Package errno 定义 AI Proxy 本地产生的公开协议错误，不转换上游响应或流式中断。
// 包级定义只读使用；需要附加内部原因时调用 Kratos 的 WithCause，不直接修改字段。
package errno

import (
	"net/http"

	kratoserrors "github.com/go-kratos/kratos/v3/errors"
)

var (
	// ErrInvalidEntryProtocol indicates a missing or invalid proxy protocol selector.
	ErrInvalidEntryProtocol = kratoserrors.BadRequest("INVALID_ENTRY_PROTOCOL", "invalid AI proxy entry protocol")
	// ErrModelOperationNotFound indicates that the OpenAI path is unregistered.
	ErrModelOperationNotFound = kratoserrors.NotFound("MODEL_OPERATION_NOT_FOUND", "model operation is not available at this path")
	// ErrModelMethodNotAllowed indicates that the path does not accept the HTTP method.
	ErrModelMethodNotAllowed = kratoserrors.New(http.StatusMethodNotAllowed, "MODEL_METHOD_NOT_ALLOWED", "HTTP method is not allowed for this model operation")
	// ErrMCPEncodingUnsupported indicates an MCP POST body that is not identity encoded.
	ErrMCPEncodingUnsupported = kratoserrors.BadRequest("MCP_ENCODING_UNSUPPORTED", "compressed MCP requests are not supported")
	// ErrInvalidModelEntry 表示模型可信入口 Header 缺失或无效。
	ErrInvalidModelEntry = kratoserrors.BadRequest("INVALID_MODEL_ENTRY", "invalid model entry")
	// ErrModelEntryUnavailable 表示请求 Context 中没有已验证的模型入口。
	ErrModelEntryUnavailable = kratoserrors.ServiceUnavailable("MODEL_ENTRY_UNAVAILABLE", "model entry is unavailable")
	// ErrInvalidMCPEntry 表示 MCP 可信入口 Header 缺失或无效。
	ErrInvalidMCPEntry = kratoserrors.BadRequest("INVALID_MCP_ENTRY", "invalid MCP entry")
	// ErrMCPEntryUnavailable 表示请求 Context 中没有已验证的 MCP 入口。
	ErrMCPEntryUnavailable = kratoserrors.ServiceUnavailable("MCP_ENTRY_UNAVAILABLE", "MCP entry is unavailable")
	// ErrModelEncodingUnsupported 表示请求正文使用了不支持的压缩编码。
	ErrModelEncodingUnsupported = kratoserrors.New(
		http.StatusUnsupportedMediaType,
		"MODEL_ENCODING_UNSUPPORTED",
		"compressed model requests are not supported",
	)
	// ErrModelRequestTooLarge 表示模型请求正文超过配置的字节上限。
	ErrModelRequestTooLarge = kratoserrors.New(
		http.StatusRequestEntityTooLarge,
		"MODEL_REQUEST_TOO_LARGE",
		"model request body is too large",
	)
	// ErrModelRequestReadFailed 表示模型请求正文读取失败。
	ErrModelRequestReadFailed = kratoserrors.BadRequest("MODEL_REQUEST_READ_FAILED", "cannot read model request body")
	// ErrMCPRequestTooLarge 表示 MCP 请求正文超过配置的字节上限。
	ErrMCPRequestTooLarge = kratoserrors.New(
		http.StatusRequestEntityTooLarge,
		"MCP_REQUEST_TOO_LARGE",
		"MCP request body is too large",
	)
	// ErrMCPRequestReadFailed 表示 MCP 请求正文读取失败。
	ErrMCPRequestReadFailed = kratoserrors.BadRequest("MCP_REQUEST_READ_FAILED", "cannot read MCP request body")
	// ErrModelInvalidArgument 表示请求不符合模型入口契约。
	ErrModelInvalidArgument = kratoserrors.BadRequest("MODEL_INVALID_ARGUMENT", "invalid model request")
	// ErrModelUnauthorized 表示客户端调用密钥缺失、无效、已停用或已过期。
	ErrModelUnauthorized = kratoserrors.Unauthorized("MODEL_UNAUTHORIZED", "invalid or expired API key")
	// ErrModelForbidden 表示客户端调用密钥无权访问请求的模型。
	ErrModelForbidden = kratoserrors.Forbidden("MODEL_FORBIDDEN", "API key is not authorized for this model")
	// ErrModelNotFound 表示当前入口没有匹配请求模型的路由。
	ErrModelNotFound = kratoserrors.NotFound("MODEL_NOT_FOUND", "model is not available at this entry")
	// ErrModelUnavailable 表示模型配置或选中的后端不可用。
	ErrModelUnavailable = kratoserrors.ServiceUnavailable("MODEL_UNAVAILABLE", "model service is unavailable")
	// ErrMCPRouteNotFound 表示当前入口没有路径完全相等的 MCP 路由。
	ErrMCPRouteNotFound = kratoserrors.NotFound("MCP_ROUTE_NOT_FOUND", "MCP route is not available at this entry")
	// ErrMCPUnauthorized 表示受保护路由缺少有效调用方密钥。
	ErrMCPUnauthorized = kratoserrors.Unauthorized("MCP_UNAUTHORIZED", "invalid or expired API key")
	// ErrMCPForbidden 表示调用方没有当前 MCP 请求的访问授权。
	ErrMCPForbidden = kratoserrors.Forbidden("MCP_FORBIDDEN", "API key is not authorized for this MCP request")
	// ErrMCPUnavailable 表示 MCP 配置或选中的后端不可用。
	ErrMCPUnavailable = kratoserrors.ServiceUnavailable("MCP_UNAVAILABLE", "MCP service is unavailable")
	// ErrRequestCanceled 表示请求已被取消。
	ErrRequestCanceled = kratoserrors.ClientClosed("REQUEST_CANCELED", "request was canceled")
	// ErrDeadlineExceeded 表示请求处理超过截止时间。
	ErrDeadlineExceeded = kratoserrors.GatewayTimeout("DEADLINE_EXCEEDED", "request deadline exceeded")
	// ErrModelForwardFailed 表示调用 Envoy 模型出口失败。
	ErrModelForwardFailed = kratoserrors.New(http.StatusBadGateway, "MODEL_FORWARD_FAILED", "model forwarding failed")
	// ErrMCPForwardFailed 表示调用 Envoy MCP 出口失败。
	ErrMCPForwardFailed = kratoserrors.New(http.StatusBadGateway, "MCP_FORWARD_FAILED", "MCP forwarding failed")
	// ErrInternal 隐藏未知内部错误的实现细节。
	ErrInternal = kratoserrors.InternalServer("INTERNAL_SERVER_ERROR", "internal server error")
)
