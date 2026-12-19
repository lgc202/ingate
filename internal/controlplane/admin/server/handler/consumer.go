package handler

import (
	"context"

	"github.com/gin-gonic/gin"

	"github.com/lgc202/ingate/internal/controlplane/admin/api"
	"github.com/lgc202/ingate/internal/controlplane/admin/service"
	"github.com/lgc202/ingate/internal/controlplane/resource"
	"github.com/lgc202/ingate/internal/pkg/ginx/core"
)

// ConsumerHandler 处理调用方资源的增删改查。
type ConsumerHandler struct {
	svc *service.CRUD[resource.Consumer]
}

// NewConsumer 创建调用方处理器。
func NewConsumer(svc *service.CRUD[resource.Consumer]) *ConsumerHandler {
	return &ConsumerHandler{svc: svc}
}

// RegisterRoutes 注册 Consumer CRUD 路由。
func (h *ConsumerHandler) RegisterRoutes(rg *gin.RouterGroup) {
	consumers := rg.Group("/consumers")
	consumers.POST("", h.Create)
	consumers.GET("", h.List)
	consumers.GET("/:name", h.Get)
	consumers.PUT("/:name", h.Update)
	consumers.DELETE("/:name", h.Delete)
}

// Create 创建调用方。
func (h *ConsumerHandler) Create(c *gin.Context) {
	core.HandleJSONRequest(c, h.create)
}

// Get 读取单个调用方。
func (h *ConsumerHandler) Get(c *gin.Context) {
	ctx := c.Request.Context()
	item, err := h.svc.Get(ctx, service.NamespaceFromContext(ctx), c.Param("name"))
	core.WriteResponse(c, toConsumer(item), err)
}

// List 分页列出调用方。
func (h *ConsumerHandler) List(c *gin.Context) {
	core.HandleQueryRequest(c, h.list)
}

// Update 按乐观锁版本更新调用方。
func (h *ConsumerHandler) Update(c *gin.Context) {
	core.HandleJSONRequest(c, func(ctx context.Context, req *api.UpdateConsumerRequest) (api.Consumer, error) {
		updated, err := h.svc.Update(ctx, service.NamespaceFromContext(ctx), c.Param("name"), req.Version, resource.Consumer{
			DisplayName: req.DisplayName,
			RateLimit:   req.RateLimit,
		})

		return toConsumer(updated), err
	})
}

// Delete 删除调用方。
func (h *ConsumerHandler) Delete(c *gin.Context) {
	ctx := c.Request.Context()
	err := h.svc.Delete(ctx, service.NamespaceFromContext(ctx), c.Param("name"))
	core.WriteNoContent(c, err)
}

func (h *ConsumerHandler) create(ctx context.Context, req *api.CreateConsumerRequest) (api.Consumer, error) {
	created, err := h.svc.Create(ctx, service.NamespaceFromContext(ctx), req.Name, resource.Consumer{
		DisplayName: req.DisplayName,
		RateLimit:   req.RateLimit,
	})

	return toConsumer(created), err
}

func (h *ConsumerHandler) list(ctx context.Context, req *api.PageQuery) (*api.PageResponse[api.Consumer], error) {
	page, err := h.svc.List(ctx, toListParams(service.NamespaceFromContext(ctx), *req))
	if err != nil {
		return nil, err
	}

	items := make([]api.Consumer, len(page.Items))
	for i, item := range page.Items {
		items[i] = toConsumer(item)
	}

	return api.NewPageResponse(items, page.Total, page.Page, page.PageSize), nil
}

func toConsumer(item resource.Consumer) api.Consumer {
	return api.Consumer{
		Namespace:   item.Meta.Namespace,
		Name:        item.Meta.Name,
		UID:         item.UID,
		DisplayName: item.DisplayName,
		RateLimit:   item.RateLimit,
		Version:     item.Meta.Version,
		CreatedAt:   timePtr(item.Meta.CreatedAt),
		UpdatedAt:   timePtr(item.Meta.UpdatedAt),
	}
}
