package handler

import (
	"context"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/lgc202/ingate/internal/controlplane/admin/api"
	"github.com/lgc202/ingate/internal/controlplane/admin/server/middleware"
	"github.com/lgc202/ingate/internal/controlplane/admin/service"
	"github.com/lgc202/ingate/internal/pkg/errorsx"
	"github.com/lgc202/ingate/internal/pkg/ginx/core"
)

// AccountHandler 处理管理员登录、登出、当前账户查询与改密。
type AccountHandler struct {
	svc *service.Account
}

// NewAccount 创建账户与会话处理器。
func NewAccount(svc *service.Account) *AccountHandler {
	return &AccountHandler{svc: svc}
}

// RegisterPublicRoutes 注册无需登录态的公开鉴权路由。
func (h *AccountHandler) RegisterPublicRoutes(rg *gin.RouterGroup) {
	rg.POST("/auth/login", h.Login)
}

// RegisterRoutes 注册已认证管理员的账户与登出路由。
func (h *AccountHandler) RegisterRoutes(rg *gin.RouterGroup) {
	rg.POST("/auth/logout", h.Logout)
	rg.GET("/accounts/me", h.Current)
	rg.POST("/accounts/me/password", h.ChangePassword)
}

// Login 校验用户名密码并签发会话；浏览器请求通过 HttpOnly Cookie 下发且隐藏正文 Token。
func (h *AccountHandler) Login(c *gin.Context) {
	core.HandleJSONRequest(c, func(ctx context.Context, req *api.LoginRequest) (*api.LoginResponse, error) {
		result, err := h.svc.Login(ctx, req.Username, req.Password)
		if err != nil {
			return nil, err
		}

		c.Header("Cache-Control", "no-store")
		resp := &api.LoginResponse{
			SessionToken: result.Token,
			ExpiresAt:    timePtr(result.ExpireTime),
			Account:      toAccount(result.Account),
		}
		if c.GetHeader(middleware.BrowserHeader) == "1" {
			setSessionCookie(c, result.Token, result.ExpireTime)
			resp.SessionToken = ""
		}

		return resp, nil
	})
}

// Logout 注销当前登录会话。
func (h *AccountHandler) Logout(c *gin.Context) {
	ctx := c.Request.Context()
	session, present := service.SessionFromContext(ctx)
	if !present {
		core.WriteNoContent(c, service.ErrAuthSessionRequired)
		return
	}

	if err := h.svc.Logout(ctx, session.ID); err != nil {
		core.WriteNoContent(c, err)
		return
	}

	if c.GetHeader(middleware.BrowserHeader) == "1" {
		setSessionCookie(c, "", time.Time{})
	}

	core.WriteNoContent(c, nil)
}

// Current 返回当前登录管理员元数据（扁平对象）。
func (h *AccountHandler) Current(c *gin.Context) {
	ctx := c.Request.Context()
	session, present := service.SessionFromContext(ctx)
	if !present {
		core.WriteResponse(c, nil, service.ErrAuthSessionRequired)
		return
	}

	account, err := h.svc.Get(ctx, session.AccountID)
	core.WriteResponse(c, toAccount(account), err)
}

// ChangePassword 校验当前密码并修改管理员密码，同时失效既有会话。
func (h *AccountHandler) ChangePassword(c *gin.Context) {
	var req api.ChangePasswordRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		core.WriteNoContent(c, errorsx.ErrInvalidArgument.WithCause(err))
		return
	}

	ctx := c.Request.Context()
	session, present := service.SessionFromContext(ctx)
	if !present {
		core.WriteNoContent(c, service.ErrAuthSessionRequired)
		return
	}

	if err := h.svc.ChangePassword(ctx, session.AccountID, req.CurrentPassword, req.NewPassword); err != nil {
		core.WriteNoContent(c, err)
		return
	}

	if c.GetHeader(middleware.BrowserHeader) == "1" {
		setSessionCookie(c, "", time.Time{})
	}

	core.WriteNoContent(c, nil)
}

func setSessionCookie(c *gin.Context, token string, expires time.Time) {
	cookie := &http.Cookie{
		Name:     middleware.SessionCookie,
		Value:    token,
		Path:     "/api/admin/v1",
		HttpOnly: true,
		Secure:   true,
		SameSite: http.SameSiteStrictMode,
		Expires:  expires,
	}
	if token == "" {
		cookie.MaxAge = -1
		cookie.Expires = time.Unix(1, 0)
	}

	http.SetCookie(c.Writer, cookie)
}

func toAccount(account service.AccountInfo) *api.Account {
	return &api.Account{
		ID:       account.ID,
		Username: account.Username,
	}
}
