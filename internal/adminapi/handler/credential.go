package handler

import (
	"context"

	"github.com/gin-gonic/gin"

	"github.com/lgc202/ingate/internal/adminapi/api"
	"github.com/lgc202/ingate/internal/adminapi/service"
	"github.com/lgc202/ingate/internal/adminapi/types"
	"github.com/lgc202/ingate/internal/pkg/ginx/core"
)

// CredentialHandler 处理上游 API Key 与 TLS 证书凭据的生命周期管理。
type CredentialHandler struct {
	svc *service.Credential
}

// NewCredential 创建受管凭据处理器。
func NewCredential(svc *service.Credential) *CredentialHandler {
	return &CredentialHandler{svc: svc}
}

// RegisterRoutes 注册 Credential CRUD 路由。
func (h *CredentialHandler) RegisterRoutes(rg *gin.RouterGroup) {
	credentials := rg.Group("/credentials")
	credentials.POST("", h.Create)
	credentials.GET("", h.List)
	credentials.GET("/:name", h.Get)
	credentials.PUT("/:name", h.Update)
	credentials.DELETE("/:name", h.Delete)
}

// Create 创建 API Key 或 TLS 证书凭据。
func (h *CredentialHandler) Create(c *gin.Context) {
	core.HandleJSONRequest(c, h.create)
}

// Get 读取单个凭据元数据。
func (h *CredentialHandler) Get(c *gin.Context) {
	ctx := c.Request.Context()
	item, err := h.svc.Get(ctx, service.NamespaceFromContext(ctx), c.Param("name"))
	core.WriteResponse(c, &api.CredentialResponse{Credential: toCredential(item)}, err)
}

// List 游标分页列出凭据元数据。
func (h *CredentialHandler) List(c *gin.Context) {
	core.HandleQueryRequest(c, h.list)
}

// Update 按乐观锁版本更新凭据展示名称或密文材料。
func (h *CredentialHandler) Update(c *gin.Context) {
	core.HandleJSONRequest(c, func(ctx context.Context, req *api.UpdateCredentialRequest) (*api.CredentialResponse, error) {
		updated, err := h.svc.Update(ctx, service.CredentialUpdateParams{
			Namespace:   service.NamespaceFromContext(ctx),
			Name:        c.Param("name"),
			Version:     req.Version,
			DisplayName: req.DisplayName,
			APIKey:      req.APIKey,
			TLS:         tlsCertificateFrom(req.TLSCertificate),
		})

		return &api.CredentialResponse{Credential: toCredential(updated)}, err
	})
}

// Delete 删除受管凭据。
func (h *CredentialHandler) Delete(c *gin.Context) {
	ctx := c.Request.Context()
	err := h.svc.Delete(ctx, service.NamespaceFromContext(ctx), c.Param("name"))
	core.WriteResponse(c, api.EmptyResponse{}, err)
}

func (h *CredentialHandler) create(ctx context.Context, req *api.CreateCredentialRequest) (*api.CredentialResponse, error) {
	created, err := h.svc.Create(ctx, service.CredentialCreateParams{
		Namespace:   service.NamespaceFromContext(ctx),
		DisplayName: req.DisplayName,
		APIKey:      req.APIKey,
		TLS:         tlsCertificateFrom(req.TLSCertificate),
	})

	return &api.CredentialResponse{Credential: toCredential(created)}, err
}

func (h *CredentialHandler) list(ctx context.Context, req *api.ListCredentialsRequest) (*api.ListCredentialsResponse, error) {
	page, err := h.svc.List(ctx, types.CredentialListParams{
		Namespace: service.NamespaceFromContext(ctx),
		PageSize:  req.PageSize,
		PageToken: req.PageToken,
		Type:      credentialTypeFrom(req.Type),
	})
	if err != nil {
		return nil, err
	}

	items := make([]api.Credential, len(page.Items))
	for i, item := range page.Items {
		items[i] = toCredential(item)
	}

	return &api.ListCredentialsResponse{
		Credentials:   items,
		NextPageToken: page.NextPageToken,
	}, nil
}

func tlsCertificateFrom(cert *api.TLSCertificate) *service.TLSCertificate {
	if cert == nil {
		return nil
	}

	return &service.TLSCertificate{
		Certificate: cert.Certificate,
		PrivateKey:  cert.PrivateKey,
	}
}

func credentialTypeFrom(credentialType string) string {
	if credentialType == api.CredentialTypeTLSCertificate {
		return types.CredentialTypeTLS
	}

	return types.CredentialTypeAPIKey
}

func toCredential(item types.Credential) api.Credential {
	credentialType := api.CredentialTypeAPIKey
	if item.Type == types.CredentialTypeTLS {
		credentialType = api.CredentialTypeTLSCertificate
	}

	return api.Credential{
		Namespace:   item.Namespace,
		Name:        item.Name,
		DisplayName: item.DisplayName,
		Type:        credentialType,
		CreateTime:  timePtr(item.CreateTime),
		Version:     item.Version,
	}
}
