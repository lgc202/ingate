// Package errno 定义 Admin API 专属的对外业务错误码。
// 通用错误码（参数错误、不存在、冲突、内部错误等）直接使用 internal/pkg/errorsx。
// 所有对外 Message 均使用面向开发者与跨协议（HTTP/gRPC）的简短英文说明，前端 UI 本地化由控制台按 Reason 映射。
package errno

import (
	"net/http"

	"github.com/lgc202/ingate/internal/pkg/errorsx"
)

// Admin API 专属业务错误码。
var (
	ErrAuthInvalidCredentials = errorsx.New(http.StatusUnauthorized, "AUTH_INVALID_CREDENTIALS", "invalid username or password")
	ErrAuthSessionRequired    = errorsx.New(http.StatusUnauthorized, "AUTH_SESSION_REQUIRED", "session required")
	ErrAuthUnavailable        = errorsx.New(http.StatusServiceUnavailable, "AUTH_UNAVAILABLE", "authentication service unavailable")
	ErrCurrentPasswordInvalid = errorsx.New(http.StatusBadRequest, "CURRENT_PASSWORD_INVALID", "current password is invalid")
	ErrPasswordUnchanged      = errorsx.New(http.StatusBadRequest, "PASSWORD_UNCHANGED", "new password must differ from current password")
	ErrBrowserOriginForbidden = errorsx.New(http.StatusForbidden, "AUTH_BROWSER_ORIGIN", "browser request origin forbidden")
	ErrAccessLogUnavailable   = errorsx.New(http.StatusServiceUnavailable, "ACCESS_LOG_UNAVAILABLE", "access log query is not configured")

	ErrAIBackendDiscoveryUnavailable = errorsx.New(http.StatusBadRequest, "AI_BACKEND_DISCOVERY_UNAVAILABLE", "AI backend has no available network backend")
	ErrAIBackendDiscoveryAuthFailed  = errorsx.New(http.StatusBadGateway, "AI_BACKEND_DISCOVERY_AUTH_FAILED", "upstream rejected discovery credentials")
	ErrAIBackendDiscoveryFailed      = errorsx.New(http.StatusBadGateway, "AI_BACKEND_DISCOVERY_FAILED", "failed to discover upstream models")

	ErrMCPBackendDiscoveryUnavailable           = errorsx.New(http.StatusBadRequest, "MCP_BACKEND_DISCOVERY_UNAVAILABLE", "MCP backend has no available network backend")
	ErrMCPBackendDiscoveryCredentialUnavailable = errorsx.New(http.StatusBadRequest, "MCP_BACKEND_DISCOVERY_CREDENTIAL_UNAVAILABLE", "MCP backend upstream credential is unavailable")
	ErrMCPBackendDiscoveryFailed                = errorsx.New(http.StatusBadGateway, "MCP_BACKEND_DISCOVERY_FAILED", "failed to discover upstream MCP tools")
)
