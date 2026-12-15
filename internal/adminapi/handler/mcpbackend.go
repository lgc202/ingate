package handler

import (
	"context"

	"github.com/gin-gonic/gin"
	"k8s.io/utils/ptr"

	"github.com/lgc202/ingate/internal/adminapi/api"
	"github.com/lgc202/ingate/internal/adminapi/service"
	"github.com/lgc202/ingate/internal/pkg/ginx/core"
	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
)

// MCPBackendHandler 处理 MCP 服务 CRUD 与上游工具目录探测。
type MCPBackendHandler struct {
	svc *service.MCPBackend
}

// NewMCPBackend 创建 MCP 服务处理器。
func NewMCPBackend(svc *service.MCPBackend) *MCPBackendHandler {
	return &MCPBackendHandler{svc: svc}
}

// RegisterRoutes 注册 MCPBackend CRUD 与工具探测路由。
func (h *MCPBackendHandler) RegisterRoutes(rg *gin.RouterGroup) {
	backends := rg.Group("/mcp-backends")
	backends.POST("", h.Create)
	backends.GET("", h.List)
	backends.GET("/:name", h.Get)
	backends.PUT("/:name", h.Update)
	backends.DELETE("/:name", h.Delete)
	backends.POST("/:name/discover-tools", h.DiscoverTools)
}

// Create 创建 MCP 服务。
func (h *MCPBackendHandler) Create(c *gin.Context) {
	core.HandleJSONRequest(c, h.create)
}

// Get 读取单个 MCP 服务及可选关联摘要。
func (h *MCPBackendHandler) Get(c *gin.Context) {
	core.HandleQueryRequest(c, func(ctx context.Context, req *api.GetMCPBackendRequest) (*api.MCPBackendResponse, error) {
		info, err := h.svc.Get(ctx, service.NamespaceFromContext(ctx), c.Param("name"), req.IncludeSummary)

		return &api.MCPBackendResponse{Backend: toMCPBackend(info)}, err
	})
}

// List 分页列出 MCP 服务。
func (h *MCPBackendHandler) List(c *gin.Context) {
	core.HandleQueryRequest(c, h.list)
}

// Update 按乐观锁版本更新 MCP 服务。
func (h *MCPBackendHandler) Update(c *gin.Context) {
	core.HandleJSONRequest(c, func(ctx context.Context, req *api.UpdateMCPBackendRequest) (*api.MCPBackendResponse, error) {
		updated, err := h.svc.Update(ctx, service.NamespaceFromContext(ctx), c.Param("name"), req.Version, req.MCPBackendSpec)

		return &api.MCPBackendResponse{
			Backend: toMCPBackend(service.UpstreamInfo[gatewayv1alpha1.MCPBackendSpec]{Resource: updated}),
		}, err
	})
}

// Delete 删除 MCP 服务。
func (h *MCPBackendHandler) Delete(c *gin.Context) {
	ctx := c.Request.Context()
	err := h.svc.Delete(ctx, service.NamespaceFromContext(ctx), c.Param("name"))
	core.WriteResponse(c, api.EmptyResponse{}, err)
}

// DiscoverTools 实时探测上游可用 MCP 工具名列表。
func (h *MCPBackendHandler) DiscoverTools(c *gin.Context) {
	core.HandleEmptyJSONRequest(c, func(ctx context.Context) (*api.DiscoverToolsResponse, error) {
		names, err := h.svc.DiscoverTools(ctx, service.NamespaceFromContext(ctx), c.Param("name"))
		if err != nil {
			return nil, err
		}

		if names == nil {
			names = []string{}
		}

		return &api.DiscoverToolsResponse{ToolNames: names}, nil
	})
}

func (h *MCPBackendHandler) create(ctx context.Context, req *api.CreateMCPBackendRequest) (*api.MCPBackendResponse, error) {
	created, err := h.svc.Create(ctx, service.NamespaceFromContext(ctx), *req)

	return &api.MCPBackendResponse{
		Backend: toMCPBackend(service.UpstreamInfo[gatewayv1alpha1.MCPBackendSpec]{Resource: created}),
	}, err
}

func (h *MCPBackendHandler) list(ctx context.Context, req *api.ListMCPBackendsRequest) (*api.ListMCPBackendsResponse, error) {
	page, err := h.svc.List(ctx, service.UpstreamListParams{
		ListParams:     toListParams(service.NamespaceFromContext(ctx), req.PageQuery),
		IncludeSummary: req.IncludeSummary,
	})
	if err != nil {
		return nil, err
	}

	items := make([]api.MCPBackend, len(page.Items))
	for i, item := range page.Items {
		items[i] = toMCPBackend(item)
	}

	return &api.ListMCPBackendsResponse{
		Backends:   items,
		TotalCount: page.TotalCount,
	}, nil
}

func toMCPBackend(info service.UpstreamInfo[gatewayv1alpha1.MCPBackendSpec]) api.MCPBackend {
	item := info.Resource
	spec := item.Spec
	spec.Path = ptr.To(ptr.Deref(spec.Path, "/mcp"))

	out := api.MCPBackend{
		Name:              item.Name,
		Namespace:         item.Namespace,
		CredentialSummary: toCredentialSummary(info.CredentialSummary),
		CreateTime:        timePtr(item.CreateTime),
		Version:           item.Version,
		MCPBackendSpec:    spec,
	}
	if info.Backend != nil {
		backend := toBackend(*info.Backend)
		out.Backend = &backend
	}

	return out
}
