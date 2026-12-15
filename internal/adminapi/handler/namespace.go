package handler

import (
	"context"

	"github.com/gin-gonic/gin"

	"github.com/lgc202/ingate/internal/adminapi/api"
	"github.com/lgc202/ingate/internal/adminapi/service"
	"github.com/lgc202/ingate/internal/adminapi/types"
	"github.com/lgc202/ingate/internal/pkg/ginx/core"
)

// NamespaceHandler 处理命名空间创建与游标分页查询。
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

// List 游标分页列出命名空间。
func (h *NamespaceHandler) List(c *gin.Context) {
	core.HandleQueryRequest(c, h.list)
}

func (h *NamespaceHandler) create(ctx context.Context, req *api.CreateNamespaceRequest) (*api.NamespaceResponse, error) {
	created, err := h.svc.Create(ctx, req.Name)

	return &api.NamespaceResponse{Namespace: toNamespace(created)}, err
}

func (h *NamespaceHandler) list(ctx context.Context, req *api.ListNamespacesRequest) (*api.ListNamespacesResponse, error) {
	page, err := h.svc.List(ctx, toCursorParams("", *req))
	if err != nil {
		return nil, err
	}

	items := make([]api.Namespace, len(page.Items))
	for i, item := range page.Items {
		items[i] = toNamespace(item)
	}

	return &api.ListNamespacesResponse{
		Namespaces:    items,
		NextPageToken: page.NextPageToken,
	}, nil
}

func toNamespace(item types.Namespace) api.Namespace {
	return api.Namespace{
		Name:       item.Name,
		Phase:      item.Phase,
		CreateTime: timePtr(item.CreateTime),
		Version:    item.Version,
	}
}
