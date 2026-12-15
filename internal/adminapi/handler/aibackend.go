package handler

import (
	"context"

	"github.com/gin-gonic/gin"

	"github.com/lgc202/ingate/internal/adminapi/api"
	"github.com/lgc202/ingate/internal/adminapi/service"
	"github.com/lgc202/ingate/internal/pkg/ginx/core"
	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
)

// AIBackendHandler 处理模型服务 CRUD 与上游模型探测。
type AIBackendHandler struct {
	svc *service.AIBackend
}

// NewAIBackend 创建模型服务处理器。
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

// Create 创建模型服务。
func (h *AIBackendHandler) Create(c *gin.Context) {
	core.HandleJSONRequest(c, h.create)
}

// Get 读取单个模型服务及可选关联摘要。
func (h *AIBackendHandler) Get(c *gin.Context) {
	core.HandleQueryRequest(c, func(ctx context.Context, req *api.GetAIBackendRequest) (*api.AIBackendResponse, error) {
		info, err := h.svc.Get(ctx, service.NamespaceFromContext(ctx), c.Param("name"), req.IncludeSummary)

		return &api.AIBackendResponse{Backend: toAIBackend(info)}, err
	})
}

// List 分页列出模型服务。
func (h *AIBackendHandler) List(c *gin.Context) {
	core.HandleQueryRequest(c, h.list)
}

// Update 按乐观锁版本更新模型服务。
func (h *AIBackendHandler) Update(c *gin.Context) {
	core.HandleJSONRequest(c, func(ctx context.Context, req *api.UpdateAIBackendRequest) (*api.AIBackendResponse, error) {
		updated, err := h.svc.Update(ctx, service.NamespaceFromContext(ctx), c.Param("name"), req.Version, req.AIBackendSpec)

		return &api.AIBackendResponse{
			Backend: toAIBackend(service.UpstreamInfo[gatewayv1alpha1.AIBackendSpec]{Resource: updated}),
		}, err
	})
}

// Delete 删除模型服务。
func (h *AIBackendHandler) Delete(c *gin.Context) {
	ctx := c.Request.Context()
	err := h.svc.Delete(ctx, service.NamespaceFromContext(ctx), c.Param("name"))
	core.WriteResponse(c, api.EmptyResponse{}, err)
}

// DiscoverModels 实时探测上游可用模型列表。
func (h *AIBackendHandler) DiscoverModels(c *gin.Context) {
	core.HandleEmptyJSONRequest(c, func(ctx context.Context) (*api.DiscoverModelsResponse, error) {
		discovered, err := h.svc.DiscoverModels(ctx, service.NamespaceFromContext(ctx), c.Param("name"))
		if err != nil {
			return nil, err
		}

		models := make([]api.DiscoveredModel, len(discovered))
		for i, model := range discovered {
			models[i] = api.DiscoveredModel{ID: model.ID, OwnedBy: model.OwnedBy}
		}

		return &api.DiscoverModelsResponse{Models: models}, nil
	})
}

func (h *AIBackendHandler) create(ctx context.Context, req *api.CreateAIBackendRequest) (*api.AIBackendResponse, error) {
	created, err := h.svc.Create(ctx, service.NamespaceFromContext(ctx), *req)

	return &api.AIBackendResponse{
		Backend: toAIBackend(service.UpstreamInfo[gatewayv1alpha1.AIBackendSpec]{Resource: created}),
	}, err
}

func (h *AIBackendHandler) list(ctx context.Context, req *api.ListAIBackendsRequest) (*api.ListAIBackendsResponse, error) {
	page, err := h.svc.List(ctx, service.UpstreamListParams{
		ListParams:     toListParams(service.NamespaceFromContext(ctx), req.PageQuery),
		IncludeSummary: req.IncludeSummary,
	})
	if err != nil {
		return nil, err
	}

	items := make([]api.AIBackend, len(page.Items))
	for i, item := range page.Items {
		items[i] = toAIBackend(item)
	}

	return &api.ListAIBackendsResponse{
		Backends:   items,
		TotalCount: page.TotalCount,
	}, nil
}

func toAIBackend(info service.UpstreamInfo[gatewayv1alpha1.AIBackendSpec]) api.AIBackend {
	item := info.Resource
	out := api.AIBackend{
		Name:              item.Name,
		Namespace:         item.Namespace,
		CredentialSummary: toCredentialSummary(info.CredentialSummary),
		CreateTime:        timePtr(item.CreateTime),
		Version:           item.Version,
		AIBackendSpec:     item.Spec,
	}
	if info.Backend != nil {
		backend := toBackend(*info.Backend)
		out.Backend = &backend
	}

	return out
}
