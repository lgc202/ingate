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

// ConsumerHandler 处理调用方资源的增删改查。
type ConsumerHandler struct {
	svc *service.CRUD[gatewayv1alpha1.ConsumerSpec, types.CursorParams]
}

// NewConsumer 创建调用方处理器。
func NewConsumer(svc *service.CRUD[gatewayv1alpha1.ConsumerSpec, types.CursorParams]) *ConsumerHandler {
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
	core.WriteResponse(c, &api.ConsumerResponse{Consumer: toConsumer(item)}, err)
}

// List 游标分页列出调用方。
func (h *ConsumerHandler) List(c *gin.Context) {
	core.HandleQueryRequest(c, h.list)
}

// Update 按乐观锁版本更新调用方。
func (h *ConsumerHandler) Update(c *gin.Context) {
	core.HandleJSONRequest(c, func(ctx context.Context, req *api.UpdateConsumerRequest) (*api.ConsumerResponse, error) {
		updated, err := h.svc.Update(ctx, service.NamespaceFromContext(ctx), c.Param("name"), req.Version, req.ConsumerSpec)

		return &api.ConsumerResponse{Consumer: toConsumer(updated)}, err
	})
}

// Delete 删除调用方。
func (h *ConsumerHandler) Delete(c *gin.Context) {
	ctx := c.Request.Context()
	err := h.svc.Delete(ctx, service.NamespaceFromContext(ctx), c.Param("name"))
	core.WriteResponse(c, api.EmptyResponse{}, err)
}

func (h *ConsumerHandler) create(ctx context.Context, req *api.CreateConsumerRequest) (*api.ConsumerResponse, error) {
	created, err := h.svc.Create(ctx, service.NamespaceFromContext(ctx), *req)

	return &api.ConsumerResponse{Consumer: toConsumer(created)}, err
}

func (h *ConsumerHandler) list(ctx context.Context, req *api.ListConsumersRequest) (*api.ListConsumersResponse, error) {
	page, err := h.svc.List(ctx, toCursorParams(service.NamespaceFromContext(ctx), *req))
	if err != nil {
		return nil, err
	}

	items := make([]api.Consumer, len(page.Items))
	for i, item := range page.Items {
		items[i] = toConsumer(item)
	}

	return &api.ListConsumersResponse{
		Consumers:     items,
		NextPageToken: page.NextPageToken,
	}, nil
}

func toConsumer(item types.Resource[gatewayv1alpha1.ConsumerSpec]) api.Consumer {
	return api.Consumer{
		Namespace:    item.Namespace,
		Name:         item.Name,
		CreateTime:   timePtr(item.CreateTime),
		Version:      item.Version,
		ConsumerSpec: item.Spec,
	}
}
