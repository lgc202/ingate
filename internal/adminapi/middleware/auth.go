// Package middleware 提供 Admin API 的业务横切中间件（CSRF、会话鉴权与 Namespace 校验）。
package middleware

import (
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/lgc202/ingate/internal/adminapi/errno"
	"github.com/lgc202/ingate/internal/adminapi/service"
	"github.com/lgc202/ingate/internal/pkg/ginx/core"
)

const authorizationHeader = "Authorization"

// RequireSession 从 Authorization: Bearer 或浏览器 HttpOnly Cookie（ingate_session）读取令牌，
// 校验会话有效后将身份信息注入请求 Context。
func RequireSession(accounts *service.Account) gin.HandlerFunc {
	return func(c *gin.Context) {
		token, ok := sessionToken(c.Request)
		if !ok {
			core.WriteResponse(c, nil, errno.AuthSessionRequired.WithCause(service.ErrSessionRequired))
			return
		}

		session, err := accounts.Authenticate(c.Request.Context(), token)
		if err != nil {
			core.WriteResponse(c, nil, err)
			return
		}

		c.Request = c.Request.WithContext(service.WithSession(c.Request.Context(), session))
		c.Next()
	}
}

func sessionToken(r *http.Request) (string, bool) {
	authorization := r.Header.Get(authorizationHeader)
	cookies := r.CookiesNamed(sessionCookie)

	// 同时携带 Bearer 与 Cookie 或出现重复会话 Cookie 时视为非法凭据。
	if authorization != "" && len(cookies) > 0 {
		return "", false
	}

	if authorization != "" {
		return bearerToken(authorization)
	}

	if len(cookies) == 1 && cookies[0].Value != "" {
		return cookies[0].Value, true
	}

	return "", false
}

func bearerToken(authorization string) (string, bool) {
	parts := strings.Fields(authorization)
	if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") {
		return "", false
	}

	return parts[1], true
}
