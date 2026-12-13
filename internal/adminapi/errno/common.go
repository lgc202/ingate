// Package errno 统一维护 Admin API 的通用哨兵错误、对外业务错误码与错误映射。
package errno

import (
	"context"
	"errors"
	"net/http"

	kratoserrors "github.com/go-kratos/kratos/v3/errors"
)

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
	InvalidArgument  = kratoserrors.BadRequest("INVALID_ARGUMENT", "请求参数不合法")
	RequestCanceled  = kratoserrors.ClientClosed("REQUEST_CANCELED", "请求已取消")
	DeadlineExceeded = kratoserrors.GatewayTimeout("DEADLINE_EXCEEDED", "请求处理超时")
	Internal         = kratoserrors.InternalServer("INTERNAL_SERVER_ERROR", "服务器内部错误")

	AIBackendDiscoveryUnavailable = kratoserrors.BadRequest("AI_BACKEND_DISCOVERY_UNAVAILABLE", "模型服务未绑定可用的网络后端或节点，无法拉取上游模型列表")
	AIBackendDiscoveryAuthFailed  = kratoserrors.New(http.StatusBadGateway, "AI_BACKEND_DISCOVERY_AUTH_FAILED", "上游鉴权失败，请检查模型服务绑定的上游 API Key")
	AIBackendDiscoveryFailed      = kratoserrors.New(http.StatusBadGateway, "AI_BACKEND_DISCOVERY_FAILED", "拉取上游模型列表失败，请确认上游服务支持 OpenAI /models 接口且网络可达")

	MCPBackendDiscoveryUnavailable           = kratoserrors.BadRequest("MCP_BACKEND_DISCOVERY_UNAVAILABLE", "MCP 服务缺少可用的网络后端，无法加载工具目录")
	MCPBackendDiscoveryCredentialUnavailable = kratoserrors.BadRequest("MCP_BACKEND_DISCOVERY_UNAVAILABLE", "MCP 服务绑定的上游凭据不可用，无法加载工具目录")
	MCPBackendDiscoveryFailed                = kratoserrors.New(http.StatusBadGateway, "MCP_BACKEND_DISCOVERY_FAILED", "无法加载工具目录，请检查目标服务和上游 MCP 路径")

	AccessLogUnavailable    = kratoserrors.ServiceUnavailable("ACCESS_LOG_UNAVAILABLE", "访问日志查询未配置")
	BrowserRequestForbidden = kratoserrors.Forbidden("AUTH_BROWSER_ORIGIN", "浏览器请求来源不被允许")
	AuthInvalidCredentials  = kratoserrors.Unauthorized("AUTH_INVALID_CREDENTIALS", "用户名或密码错误")
	AuthSessionRequired     = kratoserrors.Unauthorized("AUTH_SESSION_REQUIRED", "请先登录")
	AuthUnavailable         = kratoserrors.ServiceUnavailable("AUTH_UNAVAILABLE", "认证服务暂时不可用")
	CurrentPasswordInvalid  = kratoserrors.BadRequest("CURRENT_PASSWORD_INVALID", "当前密码错误")
	PasswordUnchanged       = kratoserrors.BadRequest("PASSWORD_UNCHANGED", "新密码不能与当前密码相同")
)

// Fallback 只公开取消、超时或固定的内部错误，不透传下游错误的消息和 metadata。
func Fallback(err error) error {
	if err == nil {
		return nil
	}

	switch {
	case errors.Is(err, context.Canceled):
		return RequestCanceled.WithCause(err)
	case errors.Is(err, context.DeadlineExceeded):
		return DeadlineExceeded.WithCause(err)
	default:
		return Internal.WithCause(err)
	}
}
