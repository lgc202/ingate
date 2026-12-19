package api

import (
	"time"

	"github.com/lgc202/ingate/internal/controlplane/resource"
)

// Backend 描述对外返回的普通 HTTP 上游后端资源。
type Backend struct {
	Namespace   string                `json:"namespace"`
	Name        string                `json:"name"`
	DisplayName string                `json:"displayName"`
	Endpoints   []resource.Endpoint   `json:"endpoints"`
	TLS         *resource.UpstreamTLS `json:"tls,omitempty"`
	Version     int64                 `json:"version"`
	CreatedAt   *time.Time            `json:"createdAt"`
	UpdatedAt   *time.Time            `json:"updatedAt,omitempty"`
}

// CreateBackendRequest 定义创建普通 HTTP 上游后端请求体。
type CreateBackendRequest struct {
	Name        string                `json:"name,omitempty"`
	DisplayName string                `json:"displayName"`
	Endpoints   []resource.Endpoint   `json:"endpoints" binding:"required"`
	TLS         *resource.UpstreamTLS `json:"tls,omitempty"`
}

// UpdateBackendRequest 定义按乐观锁版本更新普通 HTTP 上游后端的请求体。
type UpdateBackendRequest struct {
	Version     int64                 `json:"version" binding:"required,min=1"`
	DisplayName string                `json:"displayName"`
	Endpoints   []resource.Endpoint   `json:"endpoints" binding:"required"`
	TLS         *resource.UpstreamTLS `json:"tls,omitempty"`
}
