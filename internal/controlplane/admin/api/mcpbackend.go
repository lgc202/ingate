package api

import (
	"time"

	"github.com/lgc202/ingate/internal/controlplane/resource"
)

// MCPBackend 描述对外返回的自包含 MCP 上游服务资源。
type MCPBackend struct {
	Namespace   string                 `json:"namespace"`
	Name        string                 `json:"name"`
	DisplayName string                 `json:"displayName"`
	Path        string                 `json:"path,omitempty"`
	Endpoints   []resource.Endpoint    `json:"endpoints"`
	TLS         *resource.UpstreamTLS  `json:"tls,omitempty"`
	Auth        *resource.UpstreamAuth `json:"auth,omitempty"`
	Version     int64                  `json:"version"`
	CreatedAt   *time.Time             `json:"createdAt"`
	UpdatedAt   *time.Time             `json:"updatedAt,omitempty"`
}

// CreateMCPBackendRequest 定义创建自包含 MCP 上游服务的请求体（支持 auth.inlineApiKey 单事务内联建凭据）。
type CreateMCPBackendRequest struct {
	Name        string                `json:"name,omitempty"`
	DisplayName string                `json:"displayName"`
	Path        string                `json:"path,omitempty"`
	Endpoints   []resource.Endpoint   `json:"endpoints" binding:"required"`
	TLS         *resource.UpstreamTLS `json:"tls,omitempty"`
	Auth        *UpstreamAuthInput    `json:"auth,omitempty"`
}

// Validate 校验内联或引用凭据字段合法性。
func (r *CreateMCPBackendRequest) Validate() error {
	return r.Auth.Validate()
}

// UpdateMCPBackendRequest 定义按乐观锁版本更新 MCP 上游服务的请求体。
type UpdateMCPBackendRequest struct {
	Version     int64                  `json:"version" binding:"required,min=1"`
	DisplayName string                 `json:"displayName"`
	Path        string                 `json:"path,omitempty"`
	Endpoints   []resource.Endpoint    `json:"endpoints" binding:"required"`
	TLS         *resource.UpstreamTLS  `json:"tls,omitempty"`
	Auth        *resource.UpstreamAuth `json:"auth,omitempty"`
}

// DiscoverToolsResponse 定义实时探测上游可用 MCP 工具名列表的响应体。
type DiscoverToolsResponse struct {
	ToolNames []string `json:"toolNames"`
}
