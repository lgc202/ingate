package handler

import (
	"context"

	"github.com/gin-gonic/gin"

	"github.com/lgc202/ingate/internal/controlplane/admin/api"
	"github.com/lgc202/ingate/internal/controlplane/admin/service"
	"github.com/lgc202/ingate/internal/controlplane/resource"
	"github.com/lgc202/ingate/internal/pkg/ginx/core"
)

// AIBackendHandler 处理自包含模型服务上游的增删改查与实时模型探测。
type AIBackendHandler struct {
	svc *service.AIBackend
}

// NewAIBackend 创建 AIBackend 处理器。
func NewAIBackend(svc *service.AIBackend) *AIBackendHandler {
	return &AIBackendHandler{svc: svc}
}

// RegisterRoutes 注册 AIBackend CRUD 与模型探测路由。
func (h *AIBackendHandler) RegisterRoutes(rg *gin.RouterGroup) {
	backends := rg.Group("/ai-backends")
	backends.POST("", h.Create)
	backends.GET("", h.List)
	backends.GET("/:name", h.Get)
	backends.PUT("/:name", h.Update)
	backends.DELETE("/:name", h.Delete)
	backends.POST("/:name/discover-models", h.DiscoverModels)
}

// Create 创建自包含模型服务上游（支持 auth.inlineApiKey 单事务建凭据）。
func (h *AIBackendHandler) Create(c *gin.Context) {
	core.HandleJSONRequest(c, h.create)
}

// Get 读取单个模型服务上游。
func (h *AIBackendHandler) Get(c *gin.Context) {
	ctx := c.Request.Context()
	item, err := h.svc.Get(ctx, service.NamespaceFromContext(ctx), c.Param("name"))
	core.WriteResponse(c, toAIBackend(item), err)
}

// List 分页列出模型服务上游。
func (h *AIBackendHandler) List(c *gin.Context) {
	core.HandleQueryRequest(c, h.list)
}

// Update 按乐观锁版本更新模型服务上游。
func (h *AIBackendHandler) Update(c *gin.Context) {
	core.HandleJSONRequest(c, func(ctx context.Context, req *api.UpdateAIBackendRequest) (api.AIBackend, error) {
		updated, err := h.svc.Update(ctx, service.NamespaceFromContext(ctx), c.Param("name"), req.Version, resource.AIBackend{
			DisplayName: req.DisplayName,
			Provider:    req.Provider,
			BasePath:    req.BasePath,
			UpstreamNetwork: resource.UpstreamNetwork{
				Endpoints: req.Endpoints,
				TLS:       req.TLS,
			},
			Auth: req.Auth,
		})

		return toAIBackend(updated), err
	})
}

// Delete 删除模型服务上游。
func (h *AIBackendHandler) Delete(c *gin.Context) {
	ctx := c.Request.Context()
	err := h.svc.Delete(ctx, service.NamespaceFromContext(ctx), c.Param("name"))
	core.WriteNoContent(c, err)
}

// DiscoverModels 实时探测上游可用模型列表。
func (h *AIBackendHandler) DiscoverModels(c *gin.Context) {
	core.HandleEmptyJSONRequest(c, func(ctx context.Context) (*api.DiscoverModelsResponse, error) {
		discovered, err := h.svc.DiscoverModels(ctx, service.NamespaceFromContext(ctx), c.Param("name"))
		if err != nil {
			return nil, err
		}

		models := make([]api.DiscoveredModel, len(discovered))
		for i, m := range discovered {
			models[i] = api.DiscoveredModel{ID: m.ID, OwnedBy: m.OwnedBy}
		}

		return &api.DiscoverModelsResponse{Models: models}, nil
	})
}

func (h *AIBackendHandler) create(ctx context.Context, req *api.CreateAIBackendRequest) (api.AIBackend, error) {
	auth, inlineKey := splitUpstreamAuth(req.Auth)
	created, err := h.svc.CreateWithInlineAuth(ctx, service.NamespaceFromContext(ctx), req.Name, resource.AIBackend{
		DisplayName: req.DisplayName,
		Provider:    req.Provider,
		BasePath:    req.BasePath,
		UpstreamNetwork: resource.UpstreamNetwork{
			Endpoints: req.Endpoints,
			TLS:       req.TLS,
		},
		Auth: auth,
	}, inlineKey)

	return toAIBackend(created), err
}

func (h *AIBackendHandler) list(ctx context.Context, req *api.PageQuery) (*api.PageResponse[api.AIBackend], error) {
	page, err := h.svc.List(ctx, toListParams(service.NamespaceFromContext(ctx), *req))
	if err != nil {
		return nil, err
	}

	items := make([]api.AIBackend, len(page.Items))
	for i, item := range page.Items {
		items[i] = toAIBackend(item)
	}

	return api.NewPageResponse(items, page.Total, page.Page, page.PageSize), nil
}

func splitUpstreamAuth(in *api.UpstreamAuthInput) (*resource.UpstreamAuth, string) {
	if in == nil {
		return nil, ""
	}

	authType := in.Type
	if authType == "" {
		authType = resource.UpstreamAuthTypeAPIKey
	}

	return &resource.UpstreamAuth{
		Type:       authType,
		Credential: in.Credential,
		Header:     in.Header,
		Prefix:     in.Prefix,
	}, in.InlineAPIKey
}

func toAIBackend(item resource.AIBackend) api.AIBackend {
	return api.AIBackend{
		Namespace:   item.Meta.Namespace,
		Name:        item.Meta.Name,
		DisplayName: item.DisplayName,
		Provider:    item.Provider,
		BasePath:    item.BasePath,
		Endpoints:   item.Endpoints,
		TLS:         item.TLS,
		Auth:        item.Auth,
		Version:     item.Meta.Version,
		CreatedAt:   timePtr(item.Meta.CreatedAt),
		UpdatedAt:   timePtr(item.Meta.UpdatedAt),
	}
}
