package handler

import (
	"context"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/lgc202/ingate/internal/controlplane/admin/api"
	"github.com/lgc202/ingate/internal/controlplane/admin/service"
	"github.com/lgc202/ingate/internal/controlplane/resource"
	"github.com/lgc202/ingate/internal/pkg/errorsx"
	"github.com/lgc202/ingate/internal/pkg/ginx/core"
)

// AccountRuleHandler 处理账号识别与登录态绑定规则的增删改查。
type AccountRuleHandler struct {
	svc *service.CRUD[resource.AccountRule]
}

// SecurityHandler 处理 API 资产目录、账号画像分页查询及权威账号封禁/解封操作。
type SecurityHandler struct {
	svc *service.Security
}

// NewAccountRule 创建账号识别规则处理器。
func NewAccountRule(svc *service.CRUD[resource.AccountRule]) *AccountRuleHandler {
	return &AccountRuleHandler{svc: svc}
}

// NewSecurity 创建安全资产与账号画像处理器。
func NewSecurity(svc *service.Security) *SecurityHandler {
	return &SecurityHandler{svc: svc}
}

// RegisterRoutes 注册账号识别规则 CRUD 路由。
func (h *AccountRuleHandler) RegisterRoutes(rg *gin.RouterGroup) {
	rules := rg.Group("/account-rules")
	rules.POST("", h.Create)
	rules.GET("", h.List)
	rules.GET("/:name", h.Get)
	rules.PUT("/:name", h.Update)
	rules.DELETE("/:name", h.Delete)
}

// Create 创建账号识别规则。
func (h *AccountRuleHandler) Create(c *gin.Context) {
	core.HandleJSONRequest(c, h.create)
}

// Get 读取单个账号识别规则。
func (h *AccountRuleHandler) Get(c *gin.Context) {
	ctx := c.Request.Context()
	item, err := h.svc.Get(ctx, service.NamespaceFromContext(ctx), c.Param("name"))
	core.WriteResponse(c, toAccountRule(item), err)
}

// List 分页列出账号识别规则。
func (h *AccountRuleHandler) List(c *gin.Context) {
	core.HandleQueryRequest(c, h.list)
}

// Update 按乐观锁版本更新账号识别规则。
func (h *AccountRuleHandler) Update(c *gin.Context) {
	core.HandleJSONRequest(c, func(ctx context.Context, req *api.UpdateAccountRuleRequest) (api.AccountRule, error) {
		updated, err := h.svc.Update(ctx, service.NamespaceFromContext(ctx), c.Param("name"), req.Version, resource.AccountRule{
			DisplayName:       req.DisplayName,
			Host:              req.Host,
			LoginPath:         req.LoginPath,
			PrincipalSource:   req.PrincipalSource,
			ExtractorKey:      req.ExtractorKey,
			LoginAccountField: req.LoginAccountField,
			SessionCookieName: req.SessionCookieName,
			SessionHeaderName: req.SessionHeaderName,
			SessionJSONField:  req.SessionJSONField,
			SessionTTLSeconds: req.SessionTTLSeconds,
			FailureMode:       req.FailureMode,
			RateLimit:         req.RateLimit,
			Enabled:           req.Enabled,
		})

		return toAccountRule(updated), err
	})
}

// Delete 删除账号识别规则。
func (h *AccountRuleHandler) Delete(c *gin.Context) {
	ctx := c.Request.Context()
	err := h.svc.Delete(ctx, service.NamespaceFromContext(ctx), c.Param("name"))
	core.WriteNoContent(c, err)
}

// RegisterRoutes 注册 API 资产与账号画像管理路由。
func (h *SecurityHandler) RegisterRoutes(rg *gin.RouterGroup) {
	rg.GET("/api-assets", h.ListAPIAssets)
	rg.GET("/account-profiles", h.ListAccountProfiles)
	rg.POST("/account-profiles/:principal/block", h.BlockAccount)
	rg.POST("/account-profiles/:principal/unblock", h.UnblockAccount)
}

// ListAPIAssets 分页列出已发现 API 资产目录。
func (h *SecurityHandler) ListAPIAssets(c *gin.Context) {
	core.HandleQueryRequest(c, func(ctx context.Context, req *api.PageQuery) (*api.PageResponse[api.APIAsset], error) {
		page, err := h.svc.ListAPIAssets(ctx, toListParams(service.NamespaceFromContext(ctx), *req))
		if err != nil {
			return nil, err
		}

		items := make([]api.APIAsset, len(page.Items))
		for i, item := range page.Items {
			items[i] = toAPIAsset(item)
		}

		return api.NewPageResponse(items, page.Total, page.Page, page.PageSize), nil
	})
}

// ListAccountProfiles 分页列出业务账号画像列表（关联 configstore.blocked_accounts 封禁状态）。
func (h *SecurityHandler) ListAccountProfiles(c *gin.Context) {
	core.HandleQueryRequest(c, func(ctx context.Context, req *api.PageQuery) (*api.PageResponse[api.AccountProfile], error) {
		page, err := h.svc.ListAccountProfiles(ctx, toListParams(service.NamespaceFromContext(ctx), *req))
		if err != nil {
			return nil, err
		}

		items := make([]api.AccountProfile, len(page.Items))
		for i, item := range page.Items {
			items[i] = toAccountProfile(item)
		}

		return api.NewPageResponse(items, page.Total, page.Page, page.PageSize), nil
	})
}

// BlockAccount 写入 configstore.blocked_accounts 封禁指定业务账号并推送 Edge 数据面实时拦截。
func (h *SecurityHandler) BlockAccount(c *gin.Context) {
	var req api.BlockAccountRequest
	if c.Request.Body != nil && c.Request.Body != http.NoBody && c.Request.ContentLength != 0 {
		if err := c.ShouldBindJSON(&req); err != nil {
			core.WriteResponse(c, nil, errorsx.ErrInvalidArgument.WithCause(err))
			return
		}
	}

	ctx := c.Request.Context()
	profile, err := h.svc.BlockAccount(ctx, service.NamespaceFromContext(ctx), c.Param("principal"), req.Reason, req.ExpiresAt)
	if err != nil {
		core.WriteResponse(c, nil, err)
		return
	}

	core.WriteResponse(c, toAccountProfile(profile), nil)
}

// UnblockAccount 解除指定业务账号封禁状态并推送 Edge 数据面实时放行。
func (h *SecurityHandler) UnblockAccount(c *gin.Context) {
	ctx := c.Request.Context()
	profile, err := h.svc.UnblockAccount(ctx, service.NamespaceFromContext(ctx), c.Param("principal"))
	if err != nil {
		core.WriteResponse(c, nil, err)
		return
	}

	core.WriteResponse(c, toAccountProfile(profile), nil)
}

func (h *AccountRuleHandler) create(ctx context.Context, req *api.CreateAccountRuleRequest) (api.AccountRule, error) {
	created, err := h.svc.Create(ctx, service.NamespaceFromContext(ctx), req.Name, resource.AccountRule{
		DisplayName:       req.DisplayName,
		Host:              req.Host,
		LoginPath:         req.LoginPath,
		PrincipalSource:   req.PrincipalSource,
		ExtractorKey:      req.ExtractorKey,
		LoginAccountField: req.LoginAccountField,
		SessionCookieName: req.SessionCookieName,
		SessionHeaderName: req.SessionHeaderName,
		SessionJSONField:  req.SessionJSONField,
		SessionTTLSeconds: req.SessionTTLSeconds,
		FailureMode:       req.FailureMode,
		RateLimit:         req.RateLimit,
		Enabled:           req.Enabled,
	})

	return toAccountRule(created), err
}

func (h *AccountRuleHandler) list(ctx context.Context, req *api.PageQuery) (*api.PageResponse[api.AccountRule], error) {
	page, err := h.svc.List(ctx, toListParams(service.NamespaceFromContext(ctx), *req))
	if err != nil {
		return nil, err
	}

	items := make([]api.AccountRule, len(page.Items))
	for i, item := range page.Items {
		items[i] = toAccountRule(item)
	}

	return api.NewPageResponse(items, page.Total, page.Page, page.PageSize), nil
}

func toAccountRule(item resource.AccountRule) api.AccountRule {
	return api.AccountRule{
		Namespace:         item.Meta.Namespace,
		Name:              item.Meta.Name,
		DisplayName:       item.DisplayName,
		Host:              item.Host,
		LoginPath:         item.LoginPath,
		PrincipalSource:   item.PrincipalSource,
		ExtractorKey:      item.ExtractorKey,
		LoginAccountField: item.LoginAccountField,
		SessionCookieName: item.SessionCookieName,
		SessionHeaderName: item.SessionHeaderName,
		SessionJSONField:  item.SessionJSONField,
		SessionTTLSeconds: item.SessionTTLSeconds,
		FailureMode:       item.FailureMode,
		RateLimit:         item.RateLimit,
		Enabled:           item.Enabled,
		Version:           item.Meta.Version,
		CreatedAt:         timePtr(item.Meta.CreatedAt),
		UpdatedAt:         timePtr(item.Meta.UpdatedAt),
	}
}

func toAPIAsset(item service.APIAsset) api.APIAsset {
	return api.APIAsset{
		Cluster:        item.Cluster,
		Namespace:      item.Namespace,
		Host:           item.Host,
		Method:         item.Method,
		PathTemplate:   item.PathTemplate,
		SampleCount:    item.SampleCount,
		ErrorCount:     item.ErrorCount,
		SuspectedLogin: item.SuspectedLogin,
		SuggestedRule:  item.SuggestedRule,
		FirstSeenAt:    item.FirstSeenAt,
		LastSeenAt:     item.LastSeenAt,
	}
}

func toAccountProfile(item service.AccountProfile) api.AccountProfile {
	return api.AccountProfile{
		Cluster:       item.Cluster,
		Namespace:     item.Namespace,
		Principal:     item.Principal,
		TotalRequests: item.TotalRequests,
		ErrorRequests: item.ErrorRequests,
		Blocked:       item.Blocked,
		LastPath:      item.LastPath,
		LastSeenAt:    item.LastSeenAt,
	}
}
