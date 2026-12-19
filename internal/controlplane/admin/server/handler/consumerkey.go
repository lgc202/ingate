package handler

import (
	"context"

	"github.com/gin-gonic/gin"

	"github.com/lgc202/ingate/internal/controlplane/admin/api"
	"github.com/lgc202/ingate/internal/controlplane/admin/service"
	"github.com/lgc202/ingate/internal/controlplane/resource"
	"github.com/lgc202/ingate/internal/pkg/ginx/core"
)

// ConsumerKeyHandler 处理下游调用密钥的签发、分页查询、更新与吊销。
type ConsumerKeyHandler struct {
	svc *service.ConsumerKey
}

// NewConsumerKey 创建调用密钥处理器。
func NewConsumerKey(svc *service.ConsumerKey) *ConsumerKeyHandler {
	return &ConsumerKeyHandler{svc: svc}
}

// RegisterRoutes 注册调用密钥 CRUD 路由。
func (h *ConsumerKeyHandler) RegisterRoutes(rg *gin.RouterGroup) {
	keys := rg.Group("/consumer-keys")
	keys.POST("", h.Create)
	keys.GET("", h.List)
	keys.GET("/:name", h.Get)
	keys.PUT("/:name", h.Update)
	keys.DELETE("/:name", h.Delete)
}

// Create 生成调用密钥并一次性返回明文。
func (h *ConsumerKeyHandler) Create(c *gin.Context) {
	core.HandleJSONRequest(c, h.create)
}

// Get 读取单个调用密钥元数据。
func (h *ConsumerKeyHandler) Get(c *gin.Context) {
	ctx := c.Request.Context()
	item, err := h.svc.Get(ctx, service.NamespaceFromContext(ctx), c.Param("name"))
	core.WriteResponse(c, toConsumerKey(item), err)
}

// List 按调用方与关键词分页列出调用密钥元数据。
func (h *ConsumerKeyHandler) List(c *gin.Context) {
	core.HandleQueryRequest(c, h.list)
}

// Update 按乐观锁版本更新调用密钥元数据。
func (h *ConsumerKeyHandler) Update(c *gin.Context) {
	core.HandleJSONRequest(c, func(ctx context.Context, req *api.UpdateConsumerKeyRequest) (api.ConsumerKey, error) {
		updated, err := h.svc.Update(ctx, service.ConsumerKeyUpdateParams{
			Namespace:   service.NamespaceFromContext(ctx),
			Name:        c.Param("name"),
			Version:     req.Version,
			DisplayName: req.DisplayName,
			Enabled:     req.Enabled,
			ExpiresAt:   req.ExpiresAt,
		})

		return toConsumerKey(updated), err
	})
}

// Delete 吊销并删除指定调用密钥。
func (h *ConsumerKeyHandler) Delete(c *gin.Context) {
	ctx := c.Request.Context()
	err := h.svc.Delete(ctx, service.NamespaceFromContext(ctx), c.Param("name"))
	core.WriteNoContent(c, err)
}

func (h *ConsumerKeyHandler) create(ctx context.Context, req *api.CreateConsumerKeyRequest) (*api.CreateConsumerKeyResponse, error) {
	enabled := true
	if req.Enabled != nil {
		enabled = *req.Enabled
	}

	result, err := h.svc.Create(ctx, service.ConsumerKeyCreateParams{
		Namespace:   service.NamespaceFromContext(ctx),
		Name:        req.Name,
		DisplayName: req.DisplayName,
		Consumer:    req.Consumer,
		Enabled:     enabled,
		ExpiresAt:   req.ExpiresAt,
	})
	if err != nil {
		return nil, err
	}

	return &api.CreateConsumerKeyResponse{
		ConsumerKey:  toConsumerKey(result.ConsumerKey),
		PlaintextKey: result.PlaintextKey,
	}, nil
}

func (h *ConsumerKeyHandler) list(ctx context.Context, req *api.ListConsumerKeysRequest) (*api.PageResponse[api.ConsumerKey], error) {
	page, err := h.svc.List(ctx, service.ListParams{
		Namespace: service.NamespaceFromContext(ctx),
		Query:     req.Q,
		Page:      req.Page,
		PageSize:  req.PageSize,
		Consumer:  req.Consumer,
	})
	if err != nil {
		return nil, err
	}

	items := make([]api.ConsumerKey, len(page.Items))
	for i, item := range page.Items {
		items[i] = toConsumerKey(item)
	}

	return api.NewPageResponse(items, page.Total, page.Page, page.PageSize), nil
}

func toConsumerKey(item resource.ConsumerKey) api.ConsumerKey {
	return api.ConsumerKey{
		Namespace:   item.Meta.Namespace,
		Name:        item.Meta.Name,
		DisplayName: item.DisplayName,
		Consumer:    item.Consumer,
		KeyPrefix:   item.KeyPrefix,
		Enabled:     item.Enabled,
		ExpiresAt:   item.ExpiresAt,
		Version:     item.Meta.Version,
		CreatedAt:   timePtr(item.Meta.CreatedAt),
		UpdatedAt:   timePtr(item.Meta.UpdatedAt),
	}
}
