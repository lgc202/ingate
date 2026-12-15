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

// HTTPRouteHandler 处理 HTTPRoute 资源的增删改查。
type HTTPRouteHandler struct {
	svc *service.CRUD[gatewayv1alpha1.HTTPRouteSpec, types.RouteListParams]
}

// NewHTTPRoute 创建 HTTPRoute 处理器。
func NewHTTPRoute(svc *service.CRUD[gatewayv1alpha1.HTTPRouteSpec, types.RouteListParams]) *HTTPRouteHandler {
	return &HTTPRouteHandler{svc: svc}
}

// RegisterRoutes 注册 HTTPRoute CRUD 路由。
func (h *HTTPRouteHandler) RegisterRoutes(rg *gin.RouterGroup) {
	routes := rg.Group("/http-routes")
	routes.POST("", h.Create)
	routes.GET("", h.List)
	routes.GET("/:name", h.Get)
	routes.PUT("/:name", h.Update)
	routes.DELETE("/:name", h.Delete)
}

// Create 创建 HTTPRoute。
func (h *HTTPRouteHandler) Create(c *gin.Context) {
	core.HandleJSONRequest(c, h.create)
}

// Get 读取单个 HTTPRoute。
func (h *HTTPRouteHandler) Get(c *gin.Context) {
	ctx := c.Request.Context()
	item, err := h.svc.Get(ctx, service.NamespaceFromContext(ctx), c.Param("name"))
	core.WriteResponse(c, &api.HTTPRouteResponse{Route: toHTTPRoute(item)}, err)
}

// List 分页列出 HTTPRoute。
func (h *HTTPRouteHandler) List(c *gin.Context) {
	core.HandleQueryRequest(c, h.list)
}

// Update 按乐观锁版本更新 HTTPRoute。
func (h *HTTPRouteHandler) Update(c *gin.Context) {
	core.HandleJSONRequest(c, func(ctx context.Context, req *api.UpdateHTTPRouteRequest) (*api.HTTPRouteResponse, error) {
		updated, err := h.svc.Update(ctx, service.NamespaceFromContext(ctx), c.Param("name"), req.Version, req.HTTPRouteSpec)

		return &api.HTTPRouteResponse{Route: toHTTPRoute(updated)}, err
	})
}

// Delete 删除 HTTPRoute。
func (h *HTTPRouteHandler) Delete(c *gin.Context) {
	ctx := c.Request.Context()
	err := h.svc.Delete(ctx, service.NamespaceFromContext(ctx), c.Param("name"))
	core.WriteResponse(c, api.EmptyResponse{}, err)
}

func (h *HTTPRouteHandler) create(ctx context.Context, req *api.CreateHTTPRouteRequest) (*api.HTTPRouteResponse, error) {
	created, err := h.svc.Create(ctx, service.NamespaceFromContext(ctx), *req)

	return &api.HTTPRouteResponse{Route: toHTTPRoute(created)}, err
}

func (h *HTTPRouteHandler) list(ctx context.Context, req *api.ListHTTPRoutesRequest) (*api.ListHTTPRoutesResponse, error) {
	page, err := h.svc.List(ctx, toRouteListParams(service.NamespaceFromContext(ctx), *req))
	if err != nil {
		return nil, err
	}

	items := make([]api.HTTPRoute, len(page.Items))
	for i, item := range page.Items {
		items[i] = toHTTPRoute(item)
	}

	return &api.ListHTTPRoutesResponse{
		Routes:     items,
		TotalCount: page.TotalCount,
	}, nil
}

func toHTTPRoute(item types.Resource[gatewayv1alpha1.HTTPRouteSpec]) api.HTTPRoute {
	return api.HTTPRoute{
		Name:          item.Name,
		Namespace:     item.Namespace,
		CreateTime:    timePtr(item.CreateTime),
		Version:       item.Version,
		HTTPRouteSpec: item.Spec,
	}
}
