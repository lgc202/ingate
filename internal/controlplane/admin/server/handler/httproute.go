package handler

import (
	"context"

	"github.com/gin-gonic/gin"

	"github.com/lgc202/ingate/internal/controlplane/admin/api"
	"github.com/lgc202/ingate/internal/controlplane/admin/service"
	"github.com/lgc202/ingate/internal/controlplane/resource"
	"github.com/lgc202/ingate/internal/pkg/ginx/core"
)

// HTTPRouteHandler 处理 HTTPRoute 资源的增删改查。
type HTTPRouteHandler struct {
	svc *service.CRUD[resource.HTTPRoute]
}

// NewHTTPRoute 创建 HTTPRoute 处理器。
func NewHTTPRoute(svc *service.CRUD[resource.HTTPRoute]) *HTTPRouteHandler {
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
	core.WriteResponse(c, toHTTPRoute(item), err)
}

// List 按网关、后端与关键词分页列出 HTTPRoute。
func (h *HTTPRouteHandler) List(c *gin.Context) {
	core.HandleQueryRequest(c, h.list)
}

// Update 按乐观锁版本更新 HTTPRoute。
func (h *HTTPRouteHandler) Update(c *gin.Context) {
	core.HandleJSONRequest(c, func(ctx context.Context, req *api.UpdateHTTPRouteRequest) (api.HTTPRoute, error) {
		updated, err := h.svc.Update(ctx, service.NamespaceFromContext(ctx), c.Param("name"), req.Version, resource.HTTPRoute{
			DisplayName: req.DisplayName,
			GatewayRefs: req.GatewayRefs,
			Rules:       req.Rules,
			RateLimit:   req.RateLimit,
			Plugins:     req.Plugins,
		})

		return toHTTPRoute(updated), err
	})
}

// Delete 删除 HTTPRoute。
func (h *HTTPRouteHandler) Delete(c *gin.Context) {
	ctx := c.Request.Context()
	err := h.svc.Delete(ctx, service.NamespaceFromContext(ctx), c.Param("name"))
	core.WriteNoContent(c, err)
}

func (h *HTTPRouteHandler) create(ctx context.Context, req *api.CreateHTTPRouteRequest) (api.HTTPRoute, error) {
	created, err := h.svc.Create(ctx, service.NamespaceFromContext(ctx), req.Name, resource.HTTPRoute{
		DisplayName: req.DisplayName,
		GatewayRefs: req.GatewayRefs,
		Rules:       req.Rules,
		RateLimit:   req.RateLimit,
		Plugins:     req.Plugins,
	})

	return toHTTPRoute(created), err
}

func (h *HTTPRouteHandler) list(ctx context.Context, req *api.RoutePageQuery) (*api.PageResponse[api.HTTPRoute], error) {
	page, err := h.svc.List(ctx, toRouteListParams(service.NamespaceFromContext(ctx), *req))
	if err != nil {
		return nil, err
	}

	items := make([]api.HTTPRoute, len(page.Items))
	for i, item := range page.Items {
		items[i] = toHTTPRoute(item)
	}

	return api.NewPageResponse(items, page.Total, page.Page, page.PageSize), nil
}

func toHTTPRoute(item resource.HTTPRoute) api.HTTPRoute {
	return api.HTTPRoute{
		Namespace:   item.Meta.Namespace,
		Name:        item.Meta.Name,
		DisplayName: item.DisplayName,
		GatewayRefs: item.GatewayRefs,
		Rules:       item.Rules,
		RateLimit:   item.RateLimit,
		Plugins:     item.Plugins,
		Version:     item.Meta.Version,
		CreatedAt:   timePtr(item.Meta.CreatedAt),
		UpdatedAt:   timePtr(item.Meta.UpdatedAt),
	}
}
