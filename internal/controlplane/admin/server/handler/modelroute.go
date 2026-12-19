package handler

import (
	"context"

	"github.com/gin-gonic/gin"

	"github.com/lgc202/ingate/internal/controlplane/admin/api"
	"github.com/lgc202/ingate/internal/controlplane/admin/service"
	"github.com/lgc202/ingate/internal/controlplane/resource"
	"github.com/lgc202/ingate/internal/pkg/ginx/core"
)

// ModelRouteHandler 处理 ModelRoute 资源的增删改查。
type ModelRouteHandler struct {
	svc *service.CRUD[resource.ModelRoute]
}

// NewModelRoute 创建 ModelRoute 处理器。
func NewModelRoute(svc *service.CRUD[resource.ModelRoute]) *ModelRouteHandler {
	return &ModelRouteHandler{svc: svc}
}

// RegisterRoutes 注册 ModelRoute CRUD 路由。
func (h *ModelRouteHandler) RegisterRoutes(rg *gin.RouterGroup) {
	routes := rg.Group("/model-routes")
	routes.POST("", h.Create)
	routes.GET("", h.List)
	routes.GET("/:name", h.Get)
	routes.PUT("/:name", h.Update)
	routes.DELETE("/:name", h.Delete)
}

// Create 创建 ModelRoute。
func (h *ModelRouteHandler) Create(c *gin.Context) {
	core.HandleJSONRequest(c, h.create)
}

// Get 读取单个 ModelRoute。
func (h *ModelRouteHandler) Get(c *gin.Context) {
	ctx := c.Request.Context()
	item, err := h.svc.Get(ctx, service.NamespaceFromContext(ctx), c.Param("name"))
	core.WriteResponse(c, toModelRoute(item), err)
}

// List 按网关、后端与关键词分页列出 ModelRoute。
func (h *ModelRouteHandler) List(c *gin.Context) {
	core.HandleQueryRequest(c, h.list)
}

// Update 按乐观锁版本更新 ModelRoute。
func (h *ModelRouteHandler) Update(c *gin.Context) {
	core.HandleJSONRequest(c, func(ctx context.Context, req *api.UpdateModelRouteRequest) (api.ModelRoute, error) {
		updated, err := h.svc.Update(ctx, service.NamespaceFromContext(ctx), c.Param("name"), req.Version, resource.ModelRoute{
			DisplayName:    req.DisplayName,
			GatewayRefs:    req.GatewayRefs,
			Rules:          req.Rules,
			Authentication: req.Authentication,
			RateLimit:      req.RateLimit,
			Plugins:        req.Plugins,
		})

		return toModelRoute(updated), err
	})
}

// Delete 删除 ModelRoute。
func (h *ModelRouteHandler) Delete(c *gin.Context) {
	ctx := c.Request.Context()
	err := h.svc.Delete(ctx, service.NamespaceFromContext(ctx), c.Param("name"))
	core.WriteNoContent(c, err)
}

func (h *ModelRouteHandler) create(ctx context.Context, req *api.CreateModelRouteRequest) (api.ModelRoute, error) {
	created, err := h.svc.Create(ctx, service.NamespaceFromContext(ctx), req.Name, resource.ModelRoute{
		DisplayName:    req.DisplayName,
		GatewayRefs:    req.GatewayRefs,
		Rules:          req.Rules,
		Authentication: req.Authentication,
		RateLimit:      req.RateLimit,
		Plugins:        req.Plugins,
	})

	return toModelRoute(created), err
}

func (h *ModelRouteHandler) list(ctx context.Context, req *api.RoutePageQuery) (*api.PageResponse[api.ModelRoute], error) {
	page, err := h.svc.List(ctx, toRouteListParams(service.NamespaceFromContext(ctx), *req))
	if err != nil {
		return nil, err
	}

	items := make([]api.ModelRoute, len(page.Items))
	for i, item := range page.Items {
		items[i] = toModelRoute(item)
	}

	return api.NewPageResponse(items, page.Total, page.Page, page.PageSize), nil
}

func toModelRoute(item resource.ModelRoute) api.ModelRoute {
	return api.ModelRoute{
		Namespace:      item.Meta.Namespace,
		Name:           item.Meta.Name,
		DisplayName:    item.DisplayName,
		GatewayRefs:    item.GatewayRefs,
		Rules:          item.Rules,
		Authentication: item.Authentication,
		RateLimit:      item.RateLimit,
		Plugins:        item.Plugins,
		Version:        item.Meta.Version,
		CreatedAt:      timePtr(item.Meta.CreatedAt),
		UpdatedAt:      timePtr(item.Meta.UpdatedAt),
	}
}
