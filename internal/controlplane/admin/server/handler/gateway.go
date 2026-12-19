package handler

import (
	"context"

	"github.com/gin-gonic/gin"

	"github.com/lgc202/ingate/internal/controlplane/admin/api"
	"github.com/lgc202/ingate/internal/controlplane/admin/service"
	"github.com/lgc202/ingate/internal/controlplane/resource"
	"github.com/lgc202/ingate/internal/pkg/ginx/core"
)

// GatewayHandler 处理 Gateway 资源的增删改查。
type GatewayHandler struct {
	svc *service.CRUD[resource.Gateway]
}

// NewGateway 创建 Gateway 处理器。
func NewGateway(svc *service.CRUD[resource.Gateway]) *GatewayHandler {
	return &GatewayHandler{svc: svc}
}

// RegisterRoutes 注册 Gateway CRUD 路由。
func (h *GatewayHandler) RegisterRoutes(rg *gin.RouterGroup) {
	gateways := rg.Group("/gateways")
	gateways.POST("", h.Create)
	gateways.GET("", h.List)
	gateways.GET("/:name", h.Get)
	gateways.PUT("/:name", h.Update)
	gateways.DELETE("/:name", h.Delete)
}

// Create 创建 Gateway。
func (h *GatewayHandler) Create(c *gin.Context) {
	core.HandleJSONRequest(c, h.create)
}

// Get 读取单个 Gateway。
func (h *GatewayHandler) Get(c *gin.Context) {
	ctx := c.Request.Context()
	item, err := h.svc.Get(ctx, service.NamespaceFromContext(ctx), c.Param("name"))
	core.WriteResponse(c, toGateway(item), err)
}

// List 分页列出 Gateway。
func (h *GatewayHandler) List(c *gin.Context) {
	core.HandleQueryRequest(c, h.list)
}

// Update 按乐观锁版本更新 Gateway。
func (h *GatewayHandler) Update(c *gin.Context) {
	core.HandleJSONRequest(c, func(ctx context.Context, req *api.UpdateGatewayRequest) (api.Gateway, error) {
		updated, err := h.svc.Update(ctx, service.NamespaceFromContext(ctx), c.Param("name"), req.Version, resource.Gateway{
			DisplayName: req.DisplayName,
			Listeners:   req.Listeners,
			Plugins:     req.Plugins,
		})

		return toGateway(updated), err
	})
}

// Delete 删除 Gateway。
func (h *GatewayHandler) Delete(c *gin.Context) {
	ctx := c.Request.Context()
	err := h.svc.Delete(ctx, service.NamespaceFromContext(ctx), c.Param("name"))
	core.WriteNoContent(c, err)
}

func (h *GatewayHandler) create(ctx context.Context, req *api.CreateGatewayRequest) (api.Gateway, error) {
	created, err := h.svc.Create(ctx, service.NamespaceFromContext(ctx), req.Name, resource.Gateway{
		DisplayName: req.DisplayName,
		Listeners:   req.Listeners,
		Plugins:     req.Plugins,
	})

	return toGateway(created), err
}

func (h *GatewayHandler) list(ctx context.Context, req *api.PageQuery) (*api.PageResponse[api.Gateway], error) {
	page, err := h.svc.List(ctx, toListParams(service.NamespaceFromContext(ctx), *req))
	if err != nil {
		return nil, err
	}

	items := make([]api.Gateway, len(page.Items))
	for i, item := range page.Items {
		items[i] = toGateway(item)
	}

	return api.NewPageResponse(items, page.Total, page.Page, page.PageSize), nil
}

func toGateway(item resource.Gateway) api.Gateway {
	return api.Gateway{
		Namespace:   item.Meta.Namespace,
		Name:        item.Meta.Name,
		DisplayName: item.DisplayName,
		Listeners:   item.Listeners,
		Plugins:     item.Plugins,
		Version:     item.Meta.Version,
		CreatedAt:   timePtr(item.Meta.CreatedAt),
		UpdatedAt:   timePtr(item.Meta.UpdatedAt),
	}
}
