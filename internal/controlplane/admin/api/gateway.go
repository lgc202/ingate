package api

import (
	"time"

	"github.com/lgc202/ingate/internal/controlplane/resource"
)

// Gateway 描述对外返回的扁平网关入口资源。
type Gateway struct {
	Namespace   string                   `json:"namespace"`
	Name        string                   `json:"name"`
	DisplayName string                   `json:"displayName"`
	Listeners   []resource.Listener      `json:"listeners"`
	Plugins     []resource.PluginBinding `json:"plugins,omitempty"`
	Version     int64                    `json:"version"`
	CreatedAt   *time.Time               `json:"createdAt"`
	UpdatedAt   *time.Time               `json:"updatedAt,omitempty"`
}

// CreateGatewayRequest 定义创建网关请求体。
type CreateGatewayRequest struct {
	Name        string                   `json:"name,omitempty"`
	DisplayName string                   `json:"displayName"`
	Listeners   []resource.Listener      `json:"listeners" binding:"required"`
	Plugins     []resource.PluginBinding `json:"plugins,omitempty"`
}

// UpdateGatewayRequest 定义按乐观锁版本更新网关的请求体。
type UpdateGatewayRequest struct {
	Version     int64                    `json:"version" binding:"required,min=1"`
	DisplayName string                   `json:"displayName"`
	Listeners   []resource.Listener      `json:"listeners" binding:"required"`
	Plugins     []resource.PluginBinding `json:"plugins,omitempty"`
}
