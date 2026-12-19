package service

import (
	"net/http"

	"github.com/lgc202/ingate/internal/pkg/errorsx"
)

// Admin API 专属业务错误码（通用错误码直接使用 internal/pkg/errorsx；
// 纯 HTTP 浏览器同源错误留在 admin/server 层，避免中间件耦合业务层）。
var (
	ErrAuthInvalidCredentials = errorsx.New(http.StatusUnauthorized, "AUTH_INVALID_CREDENTIALS", "invalid username or password")
	ErrAuthSessionRequired    = errorsx.New(http.StatusUnauthorized, "AUTH_SESSION_REQUIRED", "session required")
	ErrAuthUnavailable        = errorsx.New(http.StatusServiceUnavailable, "AUTH_UNAVAILABLE", "authentication service unavailable")
	ErrCurrentPasswordInvalid = errorsx.New(http.StatusBadRequest, "CURRENT_PASSWORD_INVALID", "current password is invalid")
	ErrPasswordUnchanged      = errorsx.New(http.StatusBadRequest, "PASSWORD_UNCHANGED", "new password must differ from current password")
	ErrAccessLogUnavailable   = errorsx.New(http.StatusServiceUnavailable, "ACCESS_LOG_UNAVAILABLE", "access log query is not configured")

	ErrAIBackendDiscoveryUnavailable = errorsx.New(http.StatusBadRequest, "AI_BACKEND_DISCOVERY_UNAVAILABLE", "AI backend has no available network backend")
	ErrAIBackendDiscoveryAuthFailed  = errorsx.New(http.StatusBadGateway, "AI_BACKEND_DISCOVERY_AUTH_FAILED", "upstream rejected discovery credentials")
	ErrAIBackendDiscoveryFailed      = errorsx.New(http.StatusBadGateway, "AI_BACKEND_DISCOVERY_FAILED", "failed to discover upstream models")

	ErrMCPBackendDiscoveryUnavailable           = errorsx.New(http.StatusBadRequest, "MCP_BACKEND_DISCOVERY_UNAVAILABLE", "MCP backend has no available network backend")
	ErrMCPBackendDiscoveryCredentialUnavailable = errorsx.New(http.StatusBadRequest, "MCP_BACKEND_DISCOVERY_CREDENTIAL_UNAVAILABLE", "MCP backend upstream credential is unavailable")
	ErrMCPBackendDiscoveryFailed                = errorsx.New(http.StatusBadGateway, "MCP_BACKEND_DISCOVERY_FAILED", "failed to discover upstream MCP tools")
)
