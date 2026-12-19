package handler

import (
	"context"

	"github.com/gin-gonic/gin"

	"github.com/lgc202/ingate/internal/controlplane/admin/api"
	"github.com/lgc202/ingate/internal/controlplane/admin/service"
	"github.com/lgc202/ingate/internal/controlplane/resource"
	"github.com/lgc202/ingate/internal/pkg/ginx/core"
)

// MCPBackendHandler 处理自包含 MCP 上游服务的增删改查与实时工具探测。
type MCPBackendHandler struct {
	svc *service.MCPBackend
}

// NewMCPBackend 创建 MCPBackend 处理器。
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

// Create 创建自包含 MCP 上游服务（支持 auth.inlineApiKey 单事务建凭据）。
func (h *MCPBackendHandler) Create(c *gin.Context) {
	core.HandleJSONRequest(c, h.create)
}

// Get 读取单个 MCP 上游服务。
func (h *MCPBackendHandler) Get(c *gin.Context) {
	ctx := c.Request.Context()
	item, err := h.svc.Get(ctx, service.NamespaceFromContext(ctx), c.Param("name"))
	core.WriteResponse(c, toMCPBackend(item), err)
}

// List 分页列出 MCP 上游服务。
func (h *MCPBackendHandler) List(c *gin.Context) {
	core.HandleQueryRequest(c, h.list)
}

// Update 按乐观锁版本更新 MCP 上游服务。
func (h *MCPBackendHandler) Update(c *gin.Context) {
	core.HandleJSONRequest(c, func(ctx context.Context, req *api.UpdateMCPBackendRequest) (api.MCPBackend, error) {
		updated, err := h.svc.Update(ctx, service.NamespaceFromContext(ctx), c.Param("name"), req.Version, resource.MCPBackend{
			DisplayName: req.DisplayName,
			Path:        req.Path,
			UpstreamNetwork: resource.UpstreamNetwork{
				Endpoints: req.Endpoints,
				TLS:       req.TLS,
			},
			Auth: req.Auth,
		})

		return toMCPBackend(updated), err
	})
}

// Delete 删除 MCP 上游服务。
func (h *MCPBackendHandler) Delete(c *gin.Context) {
	ctx := c.Request.Context()
	err := h.svc.Delete(ctx, service.NamespaceFromContext(ctx), c.Param("name"))
	core.WriteNoContent(c, err)
}

// DiscoverTools 实时探测上游可用 MCP 工具列表。
func (h *MCPBackendHandler) DiscoverTools(c *gin.Context) {
	core.HandleEmptyJSONRequest(c, func(ctx context.Context) (*api.DiscoverToolsResponse, error) {
		toolNames, err := h.svc.DiscoverTools(ctx, service.NamespaceFromContext(ctx), c.Param("name"))
		if err != nil {
			return nil, err
		}

		if toolNames == nil {
			toolNames = []string{}
		}

		return &api.DiscoverToolsResponse{ToolNames: toolNames}, nil
	})
}

func (h *MCPBackendHandler) create(ctx context.Context, req *api.CreateMCPBackendRequest) (api.MCPBackend, error) {
	auth, inlineKey := splitUpstreamAuth(req.Auth)
	created, err := h.svc.CreateWithInlineAuth(ctx, service.NamespaceFromContext(ctx), req.Name, resource.MCPBackend{
		DisplayName: req.DisplayName,
		Path:        req.Path,
		UpstreamNetwork: resource.UpstreamNetwork{
			Endpoints: req.Endpoints,
			TLS:       req.TLS,
		},
		Auth: auth,
	}, inlineKey)

	return toMCPBackend(created), err
}

func (h *MCPBackendHandler) list(ctx context.Context, req *api.PageQuery) (*api.PageResponse[api.MCPBackend], error) {
	page, err := h.svc.List(ctx, toListParams(service.NamespaceFromContext(ctx), *req))
	if err != nil {
		return nil, err
	}

	items := make([]api.MCPBackend, len(page.Items))
	for i, item := range page.Items {
		items[i] = toMCPBackend(item)
	}

	return api.NewPageResponse(items, page.Total, page.Page, page.PageSize), nil
}

func toMCPBackend(item resource.MCPBackend) api.MCPBackend {
	return api.MCPBackend{
		Namespace:   item.Meta.Namespace,
		Name:        item.Meta.Name,
		DisplayName: item.DisplayName,
		Path:        item.Path,
		Endpoints:   item.Endpoints,
		TLS:         item.TLS,
		Auth:        item.Auth,
		Version:     item.Meta.Version,
		CreatedAt:   timePtr(item.Meta.CreatedAt),
		UpdatedAt:   timePtr(item.Meta.UpdatedAt),
	}
}
