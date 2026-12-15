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

// ModelRouteHandler 处理 ModelRoute 资源的增删改查。
type ModelRouteHandler struct {
	svc *service.CRUD[gatewayv1alpha1.ModelRouteSpec, types.RouteListParams]
}

// NewModelRoute 创建 ModelRoute 处理器。
func NewModelRoute(svc *service.CRUD[gatewayv1alpha1.ModelRouteSpec, types.RouteListParams]) *ModelRouteHandler {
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
	core.WriteResponse(c, &api.ModelRouteResponse{Route: toModelRoute(item)}, err)
}

// List 分页列出 ModelRoute。
func (h *ModelRouteHandler) List(c *gin.Context) {
	core.HandleQueryRequest(c, h.list)
}

// Update 按乐观锁版本更新 ModelRoute。
func (h *ModelRouteHandler) Update(c *gin.Context) {
	core.HandleJSONRequest(c, func(ctx context.Context, req *api.UpdateModelRouteRequest) (*api.ModelRouteResponse, error) {
		updated, err := h.svc.Update(ctx, service.NamespaceFromContext(ctx), c.Param("name"), req.Version, req.ModelRouteSpec)

		return &api.ModelRouteResponse{Route: toModelRoute(updated)}, err
	})
}

// Delete 删除 ModelRoute。
func (h *ModelRouteHandler) Delete(c *gin.Context) {
	ctx := c.Request.Context()
	err := h.svc.Delete(ctx, service.NamespaceFromContext(ctx), c.Param("name"))
	core.WriteResponse(c, api.EmptyResponse{}, err)
}

func (h *ModelRouteHandler) create(ctx context.Context, req *api.CreateModelRouteRequest) (*api.ModelRouteResponse, error) {
	created, err := h.svc.Create(ctx, service.NamespaceFromContext(ctx), *req)

	return &api.ModelRouteResponse{Route: toModelRoute(created)}, err
}

func (h *ModelRouteHandler) list(ctx context.Context, req *api.ListModelRoutesRequest) (*api.ListModelRoutesResponse, error) {
	page, err := h.svc.List(ctx, toRouteListParams(service.NamespaceFromContext(ctx), *req))
	if err != nil {
		return nil, err
	}

	items := make([]api.ModelRoute, len(page.Items))
	for i, item := range page.Items {
		items[i] = toModelRoute(item)
	}

	return &api.ListModelRoutesResponse{
		Routes:     items,
		TotalCount: page.TotalCount,
	}, nil
}

func toModelRoute(item types.Resource[gatewayv1alpha1.ModelRouteSpec]) api.ModelRoute {
	return api.ModelRoute{
		Name:           item.Name,
		Namespace:      item.Namespace,
		CreateTime:     timePtr(item.CreateTime),
		Version:        item.Version,
		ModelRouteSpec: item.Spec,
	}
}
