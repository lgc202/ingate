package api

import (
	"time"

	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
)

// MCPBackend 描述对外返回的 MCP 服务资源。
type MCPBackend struct {
	Name              string                     `json:"name"`
	Namespace         string                     `json:"namespace"`
	Backend           *Backend                   `json:"backend"`
	CredentialSummary *UpstreamCredentialSummary `json:"credentialSummary"`
	CreateTime        *time.Time                 `json:"createTime"`
	Version           string                     `json:"version"`
	gatewayv1alpha1.MCPBackendSpec
}

// CreateMCPBackendRequest 定义创建 MCP 服务请求体。
type CreateMCPBackendRequest = gatewayv1alpha1.MCPBackendSpec

// UpdateMCPBackendRequest 定义按乐观锁版本更新 MCP 服务的请求体。
type UpdateMCPBackendRequest struct {
	Version string `json:"version" binding:"required"`
	gatewayv1alpha1.MCPBackendSpec
}

// GetMCPBackendRequest 定义读取单个 MCP 服务的查询参数。
type GetMCPBackendRequest = UpstreamGetQuery

// ListMCPBackendsRequest 定义分页查询 MCP 服务的查询参数。
type ListMCPBackendsRequest = UpstreamListQuery

// MCPBackendResponse 定义单个 MCP 服务响应体。
type MCPBackendResponse struct {
	Backend MCPBackend `json:"backend"`
}

// ListMCPBackendsResponse 定义 MCP 服务列表响应体。
type ListMCPBackendsResponse struct {
	Backends   []MCPBackend `json:"backends"`
	TotalCount int64        `json:"totalCount"`
}

// DiscoverToolsResponse 定义实时探测上游可用 MCP 工具名列表的响应体。
type DiscoverToolsResponse struct {
	ToolNames []string `json:"toolNames"`
}
