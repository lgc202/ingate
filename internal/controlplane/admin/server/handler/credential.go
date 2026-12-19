package handler

import (
	"context"

	"github.com/gin-gonic/gin"

	"github.com/lgc202/ingate/internal/controlplane/admin/api"
	"github.com/lgc202/ingate/internal/controlplane/admin/service"
	"github.com/lgc202/ingate/internal/controlplane/resource"
	"github.com/lgc202/ingate/internal/pkg/ginx/core"
)

// CredentialHandler 处理上游 API Key、入口 TLS 证书与上游 CA 证书束的受管凭据 CRUD。
type CredentialHandler struct {
	svc *service.Credential
}

// NewCredential 创建受管凭据处理器。
func NewCredential(svc *service.Credential) *CredentialHandler {
	return &CredentialHandler{svc: svc}
}

// RegisterRoutes 注册受管凭据 CRUD 路由。
func (h *CredentialHandler) RegisterRoutes(rg *gin.RouterGroup) {
	credentials := rg.Group("/credentials")
	credentials.POST("", h.Create)
	credentials.GET("", h.List)
	credentials.GET("/:name", h.Get)
	credentials.PUT("/:name", h.Update)
	credentials.DELETE("/:name", h.Delete)
}

// Create 创建受管凭据。
func (h *CredentialHandler) Create(c *gin.Context) {
	core.HandleJSONRequest(c, h.create)
}

// Get 读取单个受管凭据元数据。
func (h *CredentialHandler) Get(c *gin.Context) {
	ctx := c.Request.Context()
	item, err := h.svc.Get(ctx, service.NamespaceFromContext(ctx), c.Param("name"))
	core.WriteResponse(c, toCredential(item), err)
}

// List 按类型与关键词分页列出受管凭据元数据。
func (h *CredentialHandler) List(c *gin.Context) {
	core.HandleQueryRequest(c, h.list)
}

// Update 按乐观锁版本更新凭据展示名或轮换同类型载荷。
func (h *CredentialHandler) Update(c *gin.Context) {
	core.HandleJSONRequest(c, func(ctx context.Context, req *api.UpdateCredentialRequest) (api.Credential, error) {
		updated, err := h.svc.Update(ctx, service.CredentialUpdateParams{
			Namespace:      service.NamespaceFromContext(ctx),
			Name:           c.Param("name"),
			Version:        req.Version,
			DisplayName:    req.DisplayName,
			APIKey:         req.APIKey,
			CertificatePEM: req.CertificatePEM,
			PrivateKeyPEM:  req.PrivateKeyPEM,
			CABundlePEM:    req.CABundlePEM,
		})

		return toCredential(updated), err
	})
}

// Delete 校验引用完整性后删除指定凭据。
func (h *CredentialHandler) Delete(c *gin.Context) {
	ctx := c.Request.Context()
	err := h.svc.Delete(ctx, service.NamespaceFromContext(ctx), c.Param("name"))
	core.WriteNoContent(c, err)
}

func (h *CredentialHandler) create(ctx context.Context, req *api.CreateCredentialRequest) (api.Credential, error) {
	created, err := h.svc.Create(ctx, service.CredentialCreateParams{
		Namespace:      service.NamespaceFromContext(ctx),
		Name:           req.Name,
		DisplayName:    req.DisplayName,
		Type:           req.Type,
		APIKey:         req.APIKey,
		CertificatePEM: req.CertificatePEM,
		PrivateKeyPEM:  req.PrivateKeyPEM,
		CABundlePEM:    req.CABundlePEM,
	})

	return toCredential(created), err
}

func (h *CredentialHandler) list(ctx context.Context, req *api.ListCredentialsRequest) (*api.PageResponse[api.Credential], error) {
	page, err := h.svc.List(ctx, service.ListParams{
		Namespace: service.NamespaceFromContext(ctx),
		Query:     req.Q,
		Page:      req.Page,
		PageSize:  req.PageSize,
		Type:      req.Type,
	})
	if err != nil {
		return nil, err
	}

	items := make([]api.Credential, len(page.Items))
	for i, item := range page.Items {
		items[i] = toCredential(item)
	}

	return api.NewPageResponse(items, page.Total, page.Page, page.PageSize), nil
}

func toCredential(item resource.Credential) api.Credential {
	return api.Credential{
		Namespace:   item.Meta.Namespace,
		Name:        item.Meta.Name,
		DisplayName: item.DisplayName,
		Type:        item.Type,
		KeyPrefix:   item.KeyPrefix,
		TLSMeta:     item.TLSMeta,
		Version:     item.Meta.Version,
		CreatedAt:   timePtr(item.Meta.CreatedAt),
		UpdatedAt:   timePtr(item.Meta.UpdatedAt),
	}
}
