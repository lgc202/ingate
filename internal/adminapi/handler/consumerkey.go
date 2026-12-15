package handler

import (
	"context"

	"github.com/gin-gonic/gin"

	"github.com/lgc202/ingate/internal/adminapi/api"
	"github.com/lgc202/ingate/internal/adminapi/service"
	"github.com/lgc202/ingate/internal/adminapi/types"
	"github.com/lgc202/ingate/internal/pkg/ginx/core"
)

// ConsumerKeyHandler 处理调用密钥的创建、查询、更新与删除。
type ConsumerKeyHandler struct {
	svc *service.ConsumerKey
}

// NewConsumerKey 创建调用密钥处理器。
func NewConsumerKey(svc *service.ConsumerKey) *ConsumerKeyHandler {
	return &ConsumerKeyHandler{svc: svc}
}

// RegisterRoutes 注册 ConsumerKey CRUD 路由。
func (h *ConsumerKeyHandler) RegisterRoutes(rg *gin.RouterGroup) {
	keys := rg.Group("/consumer-keys")
	keys.POST("", h.Create)
	keys.GET("", h.List)
	keys.GET("/:name", h.Get)
	keys.PUT("/:name", h.Update)
	keys.DELETE("/:name", h.Delete)
}

// Create 创建调用密钥并一次性返回明文密钥与禁缓存响应头。
func (h *ConsumerKeyHandler) Create(c *gin.Context) {
	core.HandleJSONRequest(c, func(ctx context.Context, req *api.CreateConsumerKeyRequest) (*api.CreateConsumerKeyResponse, error) {
		created, err := h.svc.Create(ctx, service.ConsumerKeyCreateParams{
			Namespace:    service.NamespaceFromContext(ctx),
			DisplayName:  req.DisplayName,
			Disabled:     req.Disabled,
			ConsumerName: req.ConsumerName,
			ExpiresAt:    req.ExpiresAt,
		})
		if err != nil {
			return nil, err
		}

		c.Header("Cache-Control", "no-store")

		return &api.CreateConsumerKeyResponse{
			ConsumerKey:  toConsumerKey(created.ConsumerKey),
			PlaintextKey: created.PlaintextKey,
		}, nil
	})
}

// Get 读取单个调用密钥元数据。
func (h *ConsumerKeyHandler) Get(c *gin.Context) {
	ctx := c.Request.Context()
	item, err := h.svc.Get(ctx, service.NamespaceFromContext(ctx), c.Param("name"))
	core.WriteResponse(c, &api.ConsumerKeyResponse{ConsumerKey: toConsumerKey(item)}, err)
}

// List 游标分页列出调用密钥元数据。
func (h *ConsumerKeyHandler) List(c *gin.Context) {
	core.HandleQueryRequest(c, h.list)
}

// Update 按乐观锁版本更新调用密钥状态与过期时间。
func (h *ConsumerKeyHandler) Update(c *gin.Context) {
	core.HandleJSONRequest(c, func(ctx context.Context, req *api.UpdateConsumerKeyRequest) (*api.ConsumerKeyResponse, error) {
		updated, err := h.svc.Update(ctx, service.ConsumerKeyUpdateParams{
			Namespace:   service.NamespaceFromContext(ctx),
			Name:        c.Param("name"),
			Version:     req.Version,
			DisplayName: req.DisplayName,
			Disabled:    req.Disabled,
			ExpiresAt:   req.ExpiresAt,
		})

		return &api.ConsumerKeyResponse{ConsumerKey: toConsumerKey(updated)}, err
	})
}

// Delete 删除调用密钥。
func (h *ConsumerKeyHandler) Delete(c *gin.Context) {
	ctx := c.Request.Context()
	err := h.svc.Delete(ctx, service.NamespaceFromContext(ctx), c.Param("name"))
	core.WriteResponse(c, api.EmptyResponse{}, err)
}

func (h *ConsumerKeyHandler) list(ctx context.Context, req *api.ListConsumerKeysRequest) (*api.ListConsumerKeysResponse, error) {
	page, err := h.svc.List(ctx, types.ConsumerKeyListParams{
		Namespace:    service.NamespaceFromContext(ctx),
		PageSize:     req.PageSize,
		PageToken:    req.PageToken,
		ConsumerName: req.ConsumerName,
	})
	if err != nil {
		return nil, err
	}

	items := make([]api.ConsumerKey, len(page.Items))
	for i, item := range page.Items {
		items[i] = toConsumerKey(item)
	}

	return &api.ListConsumerKeysResponse{
		ConsumerKeys:  items,
		NextPageToken: page.NextPageToken,
	}, nil
}

func toConsumerKey(item types.ConsumerKey) api.ConsumerKey {
	return api.ConsumerKey{
		Namespace:    item.Namespace,
		Name:         item.Name,
		DisplayName:  item.DisplayName,
		KeyPrefix:    item.KeyPrefix,
		Disabled:     item.Disabled,
		ExpiresAt:    item.ExpiresAt,
		CreateTime:   timePtr(item.CreateTime),
		Version:      item.Version,
		ConsumerName: item.ConsumerName,
	}
}
