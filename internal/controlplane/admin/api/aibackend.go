package api

import (
	"time"

	"github.com/lgc202/ingate/internal/controlplane/resource"
	"github.com/lgc202/ingate/internal/pkg/gateway"
)

// DiscoveredModel 描述从上游探测到的单个模型条目。
type DiscoveredModel struct {
	ID      string `json:"id"`
	OwnedBy string `json:"ownedBy,omitempty"`
}

// AIBackend 描述对外返回的自包含模型服务上游资源。
type AIBackend struct {
	Namespace   string                 `json:"namespace"`
	Name        string                 `json:"name"`
	DisplayName string                 `json:"displayName"`
	Provider    gateway.AIProvider     `json:"provider"`
	BasePath    string                 `json:"basePath,omitempty"`
	Endpoints   []resource.Endpoint    `json:"endpoints"`
	TLS         *resource.UpstreamTLS  `json:"tls,omitempty"`
	Auth        *resource.UpstreamAuth `json:"auth,omitempty"`
	Version     int64                  `json:"version"`
	CreatedAt   *time.Time             `json:"createdAt"`
	UpdatedAt   *time.Time             `json:"updatedAt,omitempty"`
}

// CreateAIBackendRequest 定义创建自包含模型服务上游请求体（支持 auth.inlineApiKey 单事务内联建凭据）。
type CreateAIBackendRequest struct {
	Name        string                `json:"name,omitempty"`
	DisplayName string                `json:"displayName"`
	Provider    gateway.AIProvider    `json:"provider" binding:"required"`
	BasePath    string                `json:"basePath,omitempty"`
	Endpoints   []resource.Endpoint   `json:"endpoints" binding:"required"`
	TLS         *resource.UpstreamTLS `json:"tls,omitempty"`
	Auth        *UpstreamAuthInput    `json:"auth,omitempty"`
}

// Validate 校验内联或引用凭据字段合法性。
func (r *CreateAIBackendRequest) Validate() error {
	return r.Auth.Validate()
}

// UpdateAIBackendRequest 定义按乐观锁版本更新模型服务上游的请求体。
type UpdateAIBackendRequest struct {
	Version     int64                  `json:"version" binding:"required,min=1"`
	DisplayName string                 `json:"displayName"`
	Provider    gateway.AIProvider     `json:"provider" binding:"required"`
	BasePath    string                 `json:"basePath,omitempty"`
	Endpoints   []resource.Endpoint    `json:"endpoints" binding:"required"`
	TLS         *resource.UpstreamTLS  `json:"tls,omitempty"`
	Auth        *resource.UpstreamAuth `json:"auth,omitempty"`
}

// DiscoverModelsResponse 定义实时探测上游可用模型列表的响应体。
type DiscoverModelsResponse struct {
	Models []DiscoveredModel `json:"models"`
}
