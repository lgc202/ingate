package api

import (
	"time"

	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
)

// DiscoveredModel 描述从上游探测到的单个模型条目。
type DiscoveredModel struct {
	ID      string `json:"id"`
	OwnedBy string `json:"ownedBy,omitempty"`
}

// AIBackend 描述对外返回的模型服务资源。
type AIBackend struct {
	Name              string                     `json:"name"`
	Namespace         string                     `json:"namespace"`
	Backend           *Backend                   `json:"backend"`
	CredentialSummary *UpstreamCredentialSummary `json:"credentialSummary"`
	CreateTime        *time.Time                 `json:"createTime"`
	Version           string                     `json:"version"`
	gatewayv1alpha1.AIBackendSpec
}

// CreateAIBackendRequest 定义创建模型服务请求体。
type CreateAIBackendRequest = gatewayv1alpha1.AIBackendSpec

// UpdateAIBackendRequest 定义按乐观锁版本更新模型服务的请求体。
type UpdateAIBackendRequest struct {
	Version string `json:"version" binding:"required"`
	gatewayv1alpha1.AIBackendSpec
}

// GetAIBackendRequest 定义读取单个模型服务的查询参数。
type GetAIBackendRequest = UpstreamGetQuery

// ListAIBackendsRequest 定义分页查询模型服务的查询参数。
type ListAIBackendsRequest = UpstreamListQuery

// AIBackendResponse 定义单个模型服务响应体。
type AIBackendResponse struct {
	Backend AIBackend `json:"backend"`
}

// ListAIBackendsResponse 定义模型服务列表响应体。
type ListAIBackendsResponse struct {
	Backends   []AIBackend `json:"backends"`
	TotalCount int64       `json:"totalCount"`
}

// DiscoverModelsResponse 定义实时探测上游可用模型列表的响应体。
type DiscoverModelsResponse struct {
	Models []DiscoveredModel `json:"models"`
}
