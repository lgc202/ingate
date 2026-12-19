package api

import (
	"time"

	"github.com/lgc202/ingate/internal/controlplane/resource"
)

// MCPRoute 描述对外返回的扁平 MCP 路由资源。
type MCPRoute struct {
	Namespace      string                           `json:"namespace"`
	Name           string                           `json:"name"`
	DisplayName    string                           `json:"displayName"`
	GatewayRefs    []resource.GatewayRef            `json:"gatewayRefs"`
	Path           string                           `json:"path,omitempty"`
	Targets        []resource.MCPTarget             `json:"targets"`
	Authentication *resource.MCPRouteAuthentication `json:"authentication,omitempty"`
	RateLimit      *resource.RateLimitConfig        `json:"rateLimit,omitempty"`
	Plugins        []resource.PluginBinding         `json:"plugins,omitempty"`
	Version        int64                            `json:"version"`
	CreatedAt      *time.Time                       `json:"createdAt"`
	UpdatedAt      *time.Time                       `json:"updatedAt,omitempty"`
}

// CreateMCPRouteRequest 定义创建 MCP 路由请求体。
type CreateMCPRouteRequest struct {
	Name           string                           `json:"name,omitempty"`
	DisplayName    string                           `json:"displayName"`
	GatewayRefs    []resource.GatewayRef            `json:"gatewayRefs" binding:"required"`
	Path           string                           `json:"path,omitempty"`
	Targets        []resource.MCPTarget             `json:"targets" binding:"required"`
	Authentication *resource.MCPRouteAuthentication `json:"authentication,omitempty"`
	RateLimit      *resource.RateLimitConfig        `json:"rateLimit,omitempty"`
	Plugins        []resource.PluginBinding         `json:"plugins,omitempty"`
}

// UpdateMCPRouteRequest 定义按乐观锁版本更新 MCP 路由的请求体。
type UpdateMCPRouteRequest struct {
	Version        int64                            `json:"version" binding:"required,min=1"`
	DisplayName    string                           `json:"displayName"`
	GatewayRefs    []resource.GatewayRef            `json:"gatewayRefs" binding:"required"`
	Path           string                           `json:"path,omitempty"`
	Targets        []resource.MCPTarget             `json:"targets" binding:"required"`
	Authentication *resource.MCPRouteAuthentication `json:"authentication,omitempty"`
	RateLimit      *resource.RateLimitConfig        `json:"rateLimit,omitempty"`
	Plugins        []resource.PluginBinding         `json:"plugins,omitempty"`
}
