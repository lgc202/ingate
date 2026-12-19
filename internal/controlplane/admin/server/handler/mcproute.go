package handler

import (
	"context"

	"github.com/gin-gonic/gin"

	"github.com/lgc202/ingate/internal/controlplane/admin/api"
	"github.com/lgc202/ingate/internal/controlplane/admin/service"
	"github.com/lgc202/ingate/internal/controlplane/resource"
	"github.com/lgc202/ingate/internal/pkg/ginx/core"
)

// MCPRouteHandler 处理 MCPRoute 资源的增删改查。
type MCPRouteHandler struct {
	svc *service.CRUD[resource.MCPRoute]
}

// NewMCPRoute 创建 MCPRoute 处理器。
func NewMCPRoute(svc *service.CRUD[resource.MCPRoute]) *MCPRouteHandler {
	return &MCPRouteHandler{svc: svc}
}

// RegisterRoutes 注册 MCPRoute CRUD 路由。
func (h *MCPRouteHandler) RegisterRoutes(rg *gin.RouterGroup) {
	routes := rg.Group("/mcp-routes")
	routes.POST("", h.Create)
	routes.GET("", h.List)
	routes.GET("/:name", h.Get)
	routes.PUT("/:name", h.Update)
	routes.DELETE("/:name", h.Delete)
}

// Create 创建 MCPRoute。
func (h *MCPRouteHandler) Create(c *gin.Context) {
	core.HandleJSONRequest(c, h.create)
}

// Get 读取单个 MCPRoute。
func (h *MCPRouteHandler) Get(c *gin.Context) {
	ctx := c.Request.Context()
	item, err := h.svc.Get(ctx, service.NamespaceFromContext(ctx), c.Param("name"))
	core.WriteResponse(c, toMCPRoute(item), err)
}

// List 按网关、后端与关键词分页列出 MCPRoute。
func (h *MCPRouteHandler) List(c *gin.Context) {
	core.HandleQueryRequest(c, h.list)
}

// Update 按乐观锁版本更新 MCPRoute。
func (h *MCPRouteHandler) Update(c *gin.Context) {
	core.HandleJSONRequest(c, func(ctx context.Context, req *api.UpdateMCPRouteRequest) (api.MCPRoute, error) {
		updated, err := h.svc.Update(ctx, service.NamespaceFromContext(ctx), c.Param("name"), req.Version, resource.MCPRoute{
			DisplayName:    req.DisplayName,
			GatewayRefs:    req.GatewayRefs,
			Path:           req.Path,
			Targets:        req.Targets,
			Authentication: req.Authentication,
			RateLimit:      req.RateLimit,
			Plugins:        req.Plugins,
		})

		return toMCPRoute(updated), err
	})
}

// Delete 删除 MCPRoute。
func (h *MCPRouteHandler) Delete(c *gin.Context) {
	ctx := c.Request.Context()
	err := h.svc.Delete(ctx, service.NamespaceFromContext(ctx), c.Param("name"))
	core.WriteNoContent(c, err)
}

func (h *MCPRouteHandler) create(ctx context.Context, req *api.CreateMCPRouteRequest) (api.MCPRoute, error) {
	created, err := h.svc.Create(ctx, service.NamespaceFromContext(ctx), req.Name, resource.MCPRoute{
		DisplayName:    req.DisplayName,
		GatewayRefs:    req.GatewayRefs,
		Path:           req.Path,
		Targets:        req.Targets,
		Authentication: req.Authentication,
		RateLimit:      req.RateLimit,
		Plugins:        req.Plugins,
	})

	return toMCPRoute(created), err
}

func (h *MCPRouteHandler) list(ctx context.Context, req *api.RoutePageQuery) (*api.PageResponse[api.MCPRoute], error) {
	page, err := h.svc.List(ctx, toRouteListParams(service.NamespaceFromContext(ctx), *req))
	if err != nil {
		return nil, err
	}

	items := make([]api.MCPRoute, len(page.Items))
	for i, item := range page.Items {
		items[i] = toMCPRoute(item)
	}

	return api.NewPageResponse(items, page.Total, page.Page, page.PageSize), nil
}

func toMCPRoute(item resource.MCPRoute) api.MCPRoute {
	return api.MCPRoute{
		Namespace:      item.Meta.Namespace,
		Name:           item.Meta.Name,
		DisplayName:    item.DisplayName,
		GatewayRefs:    item.GatewayRefs,
		Path:           item.Path,
		Targets:        item.Targets,
		Authentication: item.Authentication,
		RateLimit:      item.RateLimit,
		Plugins:        item.Plugins,
		Version:        item.Meta.Version,
		CreatedAt:      timePtr(item.Meta.CreatedAt),
		UpdatedAt:      timePtr(item.Meta.UpdatedAt),
	}
}
