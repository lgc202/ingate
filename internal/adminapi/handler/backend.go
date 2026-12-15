package handler

import (
	"cmp"
	"context"
	"slices"

	"github.com/gin-gonic/gin"

	"github.com/lgc202/ingate/internal/adminapi/api"
	"github.com/lgc202/ingate/internal/adminapi/service"
	"github.com/lgc202/ingate/internal/adminapi/types"
	"github.com/lgc202/ingate/internal/pkg/ginx/core"
	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
)

// BackendHandler 处理网络后端资源的增删改查。
type BackendHandler struct {
	svc *service.CRUD[gatewayv1alpha1.BackendSpec, types.ListParams]
}

// NewBackend 创建网络后端处理器。
func NewBackend(svc *service.CRUD[gatewayv1alpha1.BackendSpec, types.ListParams]) *BackendHandler {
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

// Create 创建网络后端。
func (h *BackendHandler) Create(c *gin.Context) {
	core.HandleJSONRequest(c, h.create)
}

// Get 读取单个网络后端。
func (h *BackendHandler) Get(c *gin.Context) {
	ctx := c.Request.Context()
	item, err := h.svc.Get(ctx, service.NamespaceFromContext(ctx), c.Param("name"))
	core.WriteResponse(c, &api.BackendResponse{Backend: toBackend(item)}, err)
}

// List 分页列出网络后端。
func (h *BackendHandler) List(c *gin.Context) {
	core.HandleQueryRequest(c, h.list)
}

// Update 按乐观锁版本更新网络后端。
func (h *BackendHandler) Update(c *gin.Context) {
	core.HandleJSONRequest(c, func(ctx context.Context, req *api.UpdateBackendRequest) (*api.BackendResponse, error) {
		updated, err := h.svc.Update(ctx, service.NamespaceFromContext(ctx), c.Param("name"), req.Version, req.BackendSpec)

		return &api.BackendResponse{Backend: toBackend(updated)}, err
	})
}

// Delete 删除网络后端。
func (h *BackendHandler) Delete(c *gin.Context) {
	ctx := c.Request.Context()
	err := h.svc.Delete(ctx, service.NamespaceFromContext(ctx), c.Param("name"))
	core.WriteResponse(c, api.EmptyResponse{}, err)
}

func (h *BackendHandler) create(ctx context.Context, req *api.CreateBackendRequest) (*api.BackendResponse, error) {
	created, err := h.svc.Create(ctx, service.NamespaceFromContext(ctx), *req)

	return &api.BackendResponse{Backend: toBackend(created)}, err
}

func (h *BackendHandler) list(ctx context.Context, req *api.ListBackendsRequest) (*api.ListBackendsResponse, error) {
	page, err := h.svc.List(ctx, toListParams(service.NamespaceFromContext(ctx), *req))
	if err != nil {
		return nil, err
	}

	items := make([]api.Backend, len(page.Items))
	for i, item := range page.Items {
		items[i] = toBackend(item)
	}

	return &api.ListBackendsResponse{
		Backends:   items,
		TotalCount: page.TotalCount,
	}, nil
}

func toBackend(item types.Resource[gatewayv1alpha1.BackendSpec]) api.Backend {
	spec := item.Spec
	spec.Endpoints = slices.Clone(item.Spec.Endpoints)
	slices.SortFunc(spec.Endpoints, func(a, b gatewayv1alpha1.Endpoint) int {
		if c := cmp.Compare(a.Address, b.Address); c != 0 {
			return c
		}

		if c := cmp.Compare(a.Port, b.Port); c != 0 {
			return c
		}

		return cmp.Compare(a.Weight, b.Weight)
	})

	return api.Backend{
		Name:        item.Name,
		Namespace:   item.Namespace,
		CreateTime:  timePtr(item.CreateTime),
		Version:     item.Version,
		BackendSpec: spec,
	}
}
