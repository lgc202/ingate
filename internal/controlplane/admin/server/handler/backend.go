package handler

import (
	"context"

	"github.com/gin-gonic/gin"

	"github.com/lgc202/ingate/internal/controlplane/admin/api"
	"github.com/lgc202/ingate/internal/controlplane/admin/service"
	"github.com/lgc202/ingate/internal/controlplane/resource"
	"github.com/lgc202/ingate/internal/pkg/ginx/core"
)

// BackendHandler 处理普通 HTTP Backend 资源的增删改查。
type BackendHandler struct {
	svc *service.CRUD[resource.Backend]
}

// NewBackend 创建 Backend 处理器。
func NewBackend(svc *service.CRUD[resource.Backend]) *BackendHandler {
	return &BackendHandler{svc: svc}
}

// RegisterRoutes 注册 Backend CRUD 路由。
func (h *BackendHandler) RegisterRoutes(rg *gin.RouterGroup) {
	backends := rg.Group("/backends")
	backends.POST("", h.Create)
	backends.GET("", h.List)
	backends.GET("/:name", h.Get)
	backends.PUT("/:name", h.Update)
	backends.DELETE("/:name", h.Delete)
}

// Create 创建普通 HTTP Backend。
func (h *BackendHandler) Create(c *gin.Context) {
	core.HandleJSONRequest(c, h.create)
}

// Get 读取单个 Backend。
func (h *BackendHandler) Get(c *gin.Context) {
	ctx := c.Request.Context()
	item, err := h.svc.Get(ctx, service.NamespaceFromContext(ctx), c.Param("name"))
	core.WriteResponse(c, toBackend(item), err)
}

// List 分页列出 Backend。
func (h *BackendHandler) List(c *gin.Context) {
	core.HandleQueryRequest(c, h.list)
}

// Update 按乐观锁版本更新 Backend。
func (h *BackendHandler) Update(c *gin.Context) {
	core.HandleJSONRequest(c, func(ctx context.Context, req *api.UpdateBackendRequest) (api.Backend, error) {
		updated, err := h.svc.Update(ctx, service.NamespaceFromContext(ctx), c.Param("name"), req.Version, resource.Backend{
			DisplayName: req.DisplayName,
			UpstreamNetwork: resource.UpstreamNetwork{
				Endpoints: req.Endpoints,
				TLS:       req.TLS,
			},
		})

		return toBackend(updated), err
	})
}

// Delete 删除 Backend。
func (h *BackendHandler) Delete(c *gin.Context) {
	ctx := c.Request.Context()
	err := h.svc.Delete(ctx, service.NamespaceFromContext(ctx), c.Param("name"))
	core.WriteNoContent(c, err)
}

func (h *BackendHandler) create(ctx context.Context, req *api.CreateBackendRequest) (api.Backend, error) {
	created, err := h.svc.Create(ctx, service.NamespaceFromContext(ctx), req.Name, resource.Backend{
		DisplayName: req.DisplayName,
		UpstreamNetwork: resource.UpstreamNetwork{
			Endpoints: req.Endpoints,
			TLS:       req.TLS,
		},
	})

	return toBackend(created), err
}

func (h *BackendHandler) list(ctx context.Context, req *api.PageQuery) (*api.PageResponse[api.Backend], error) {
	page, err := h.svc.List(ctx, toListParams(service.NamespaceFromContext(ctx), *req))
	if err != nil {
		return nil, err
	}

	items := make([]api.Backend, len(page.Items))
	for i, item := range page.Items {
		items[i] = toBackend(item)
	}

	return api.NewPageResponse(items, page.Total, page.Page, page.PageSize), nil
}

func toBackend(item resource.Backend) api.Backend {
	return api.Backend{
		Namespace:   item.Meta.Namespace,
		Name:        item.Meta.Name,
		DisplayName: item.DisplayName,
		Endpoints:   item.Endpoints,
		TLS:         item.TLS,
		Version:     item.Meta.Version,
		CreatedAt:   timePtr(item.Meta.CreatedAt),
		UpdatedAt:   timePtr(item.Meta.UpdatedAt),
	}
}
