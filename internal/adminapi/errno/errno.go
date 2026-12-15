// Package errno 维护 Admin API 的领域哨兵错误、对外业务错误码与资源错误映射。
package errno

import (
	"errors"
	"net/http"

	"github.com/lgc202/ingate/internal/pkg/errorsx"
)

// Error 复用全仓统一的结构化 HTTP 错误类型。
type Error = errorsx.Error

// 通用存储与领域哨兵错误，由 store/service 返回，在接口边界统一映射为外部错误码。
var (
	ErrInvalid       = errors.New("invalid argument")
	ErrAlreadyExists = errors.New("already exists")
	ErrNotFound      = errors.New("not found")
	ErrConflict      = errors.New("conflict")
	ErrUnavailable   = errors.New("unavailable")
)

// 对外公开的通用与专题业务错误码。
var (
	InvalidArgument  = errorsx.InvalidArgument
	RequestCanceled  = errorsx.RequestCanceled
	DeadlineExceeded = errorsx.DeadlineExceeded
	Internal         = errorsx.Internal

	AIBackendDiscoveryUnavailable = BadRequest("AI_BACKEND_DISCOVERY_UNAVAILABLE", "模型服务未绑定可用的网络后端或节点，无法拉取上游模型列表")
	AIBackendDiscoveryAuthFailed  = New(http.StatusBadGateway, "AI_BACKEND_DISCOVERY_AUTH_FAILED", "上游鉴权失败，请检查模型服务绑定的上游 API Key")
	AIBackendDiscoveryFailed      = New(http.StatusBadGateway, "AI_BACKEND_DISCOVERY_FAILED", "拉取上游模型列表失败，请确认上游服务支持 OpenAI /models 接口且网络可达")

	MCPBackendDiscoveryUnavailable           = BadRequest("MCP_BACKEND_DISCOVERY_UNAVAILABLE", "MCP 服务缺少可用的网络后端，无法加载工具目录")
	MCPBackendDiscoveryCredentialUnavailable = BadRequest("MCP_BACKEND_DISCOVERY_UNAVAILABLE", "MCP 服务绑定的上游凭据不可用，无法加载工具目录")
	MCPBackendDiscoveryFailed                = New(http.StatusBadGateway, "MCP_BACKEND_DISCOVERY_FAILED", "无法加载工具目录，请检查目标服务和上游 MCP 路径")

	AccessLogUnavailable    = ServiceUnavailable("ACCESS_LOG_UNAVAILABLE", "访问日志查询未配置")
	BrowserRequestForbidden = Forbidden("AUTH_BROWSER_ORIGIN", "浏览器请求来源不被允许")
	AuthInvalidCredentials  = Unauthorized("AUTH_INVALID_CREDENTIALS", "用户名或密码错误")
	AuthSessionRequired     = Unauthorized("AUTH_SESSION_REQUIRED", "请先登录")
	AuthUnavailable         = ServiceUnavailable("AUTH_UNAVAILABLE", "认证服务暂时不可用")
	CurrentPasswordInvalid  = BadRequest("CURRENT_PASSWORD_INVALID", "当前密码错误")
	PasswordUnchanged       = BadRequest("PASSWORD_UNCHANGED", "新密码不能与当前密码相同")
)

// New 创建携带指定 HTTP 状态码、稳定错误码与用户提示信息的公开错误。
func New(code int, reason, message string) *Error {
	return errorsx.New(code, reason, message)
}

// BadRequest 创建 400 参数错误。
func BadRequest(reason, message string) *Error {
	return errorsx.BadRequest(reason, message)
}

// Unauthorized 创建 401 未认证错误。
func Unauthorized(reason, message string) *Error {
	return errorsx.Unauthorized(reason, message)
}

// Forbidden 创建 403 拒绝访问错误。
func Forbidden(reason, message string) *Error {
	return errorsx.Forbidden(reason, message)
}

// NotFound 创建 404 资源不存在错误。
func NotFound(reason, message string) *Error {
	return errorsx.NotFound(reason, message)
}

// Conflict 创建 409 冲突错误。
func Conflict(reason, message string) *Error {
	return errorsx.Conflict(reason, message)
}

// InternalServer 创建 500 内部错误。
func InternalServer(reason, message string) *Error {
	return errorsx.InternalServer(reason, message)
}

// ServiceUnavailable 创建 503 服务不可用错误。
func ServiceUnavailable(reason, message string) *Error {
	return errorsx.ServiceUnavailable(reason, message)
}

// GatewayTimeout 创建 504 网关超时错误。
func GatewayTimeout(reason, message string) *Error {
	return errorsx.GatewayTimeout(reason, message)
}

// Fallback 只公开取消、超时或固定的内部错误，不透传下游错误的消息。
func Fallback(err error) *Error {
	return errorsx.Fallback(err)
}
