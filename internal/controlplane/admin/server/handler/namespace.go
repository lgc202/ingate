package handler

import (
	"context"

	"github.com/gin-gonic/gin"

	"github.com/lgc202/ingate/internal/controlplane/admin/api"
	"github.com/lgc202/ingate/internal/controlplane/admin/service"
	"github.com/lgc202/ingate/internal/controlplane/resource"
	"github.com/lgc202/ingate/internal/pkg/ginx/core"
)

// NamespaceHandler 处理命名空间创建与分页查询。
type NamespaceHandler struct {
	svc *service.Namespace
}

// NewNamespace 创建命名空间处理器。
func NewNamespace(svc *service.Namespace) *NamespaceHandler {
	return &NamespaceHandler{svc: svc}
}

// RegisterRoutes 注册 Namespace 路由。
func (h *NamespaceHandler) RegisterRoutes(rg *gin.RouterGroup) {
	namespaces := rg.Group("/namespaces")
	namespaces.POST("", h.Create)
	namespaces.GET("", h.List)
}

// Create 创建命名空间。
func (h *NamespaceHandler) Create(c *gin.Context) {
	core.HandleJSONRequest(c, h.create)
}

// List 分页列出命名空间。
func (h *NamespaceHandler) List(c *gin.Context) {
	core.HandleQueryRequest(c, h.list)
}

func (h *NamespaceHandler) create(ctx context.Context, req *api.CreateNamespaceRequest) (api.Namespace, error) {
	created, err := h.svc.Create(ctx, req.Name)

	return toNamespace(created), err
}

func (h *NamespaceHandler) list(ctx context.Context, req *api.ListNamespacesRequest) (*api.PageResponse[api.Namespace], error) {
	page, err := h.svc.List(ctx, toListParams("", *req))
	if err != nil {
		return nil, err
	}

	items := make([]api.Namespace, len(page.Items))
	for i, item := range page.Items {
		items[i] = toNamespace(item)
	}

	return api.NewPageResponse(items, page.Total, page.Page, page.PageSize), nil
}

func toNamespace(item resource.Namespace) api.Namespace {
	return api.Namespace{
		Name:      item.Name,
		Version:   item.Version,
		CreatedAt: timePtr(item.CreatedAt),
		UpdatedAt: timePtr(item.UpdatedAt),
	}
}
