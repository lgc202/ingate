package handler

import (
	"context"

	"github.com/gin-gonic/gin"

	"github.com/lgc202/ingate/internal/adminapi/api"
	"github.com/lgc202/ingate/internal/adminapi/service"
	"github.com/lgc202/ingate/internal/adminapi/types"
	"github.com/lgc202/ingate/internal/pkg/ginx/core"
	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
)

// MCPRouteHandler 处理 MCPRoute 资源的增删改查。
type MCPRouteHandler struct {
	svc *service.CRUD[gatewayv1alpha1.MCPRouteSpec, types.RouteListParams]
}

// NewMCPRoute 创建 MCPRoute 处理器。
func NewMCPRoute(svc *service.CRUD[gatewayv1alpha1.MCPRouteSpec, types.RouteListParams]) *MCPRouteHandler {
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
	core.WriteResponse(c, &api.MCPRouteResponse{Route: toMCPRoute(item)}, err)
}

// List 分页列出 MCPRoute。
func (h *MCPRouteHandler) List(c *gin.Context) {
	core.HandleQueryRequest(c, h.list)
}

// Update 按乐观锁版本更新 MCPRoute。
func (h *MCPRouteHandler) Update(c *gin.Context) {
	core.HandleJSONRequest(c, func(ctx context.Context, req *api.UpdateMCPRouteRequest) (*api.MCPRouteResponse, error) {
		updated, err := h.svc.Update(ctx, service.NamespaceFromContext(ctx), c.Param("name"), req.Version, req.MCPRouteSpec)

		return &api.MCPRouteResponse{Route: toMCPRoute(updated)}, err
	})
}

// Delete 删除 MCPRoute。
func (h *MCPRouteHandler) Delete(c *gin.Context) {
	ctx := c.Request.Context()
	err := h.svc.Delete(ctx, service.NamespaceFromContext(ctx), c.Param("name"))
	core.WriteResponse(c, api.EmptyResponse{}, err)
}

func (h *MCPRouteHandler) create(ctx context.Context, req *api.CreateMCPRouteRequest) (*api.MCPRouteResponse, error) {
	created, err := h.svc.Create(ctx, service.NamespaceFromContext(ctx), *req)

	return &api.MCPRouteResponse{Route: toMCPRoute(created)}, err
}

func (h *MCPRouteHandler) list(ctx context.Context, req *api.ListMCPRoutesRequest) (*api.ListMCPRoutesResponse, error) {
	page, err := h.svc.List(ctx, toRouteListParams(service.NamespaceFromContext(ctx), *req))
	if err != nil {
		return nil, err
	}

	items := make([]api.MCPRoute, len(page.Items))
	for i, item := range page.Items {
		items[i] = toMCPRoute(item)
	}

	return &api.ListMCPRoutesResponse{
		Routes:     items,
		TotalCount: page.TotalCount,
	}, nil
}

func toMCPRoute(item types.Resource[gatewayv1alpha1.MCPRouteSpec]) api.MCPRoute {
	return api.MCPRoute{
		Name:         item.Name,
		Namespace:    item.Namespace,
		CreateTime:   timePtr(item.CreateTime),
		Version:      item.Version,
		MCPRouteSpec: item.Spec,
	}
}
