package api

import (
	"time"

	"github.com/lgc202/ingate/internal/controlplane/resource"
)

// HTTPRoute 描述对外返回的扁平 HTTP 路由资源。
type HTTPRoute struct {
	Namespace   string                    `json:"namespace"`
	Name        string                    `json:"name"`
	DisplayName string                    `json:"displayName"`
	GatewayRefs []resource.GatewayRef     `json:"gatewayRefs"`
	Rules       []resource.HTTPRouteRule  `json:"rules"`
	RateLimit   *resource.RateLimitConfig `json:"rateLimit,omitempty"`
	Plugins     []resource.PluginBinding  `json:"plugins,omitempty"`
	Version     int64                     `json:"version"`
	CreatedAt   *time.Time                `json:"createdAt"`
	UpdatedAt   *time.Time                `json:"updatedAt,omitempty"`
}

// CreateHTTPRouteRequest 定义创建 HTTP 路由请求体。
type CreateHTTPRouteRequest struct {
	Name        string                    `json:"name,omitempty"`
	DisplayName string                    `json:"displayName"`
	GatewayRefs []resource.GatewayRef     `json:"gatewayRefs" binding:"required"`
	Rules       []resource.HTTPRouteRule  `json:"rules" binding:"required"`
	RateLimit   *resource.RateLimitConfig `json:"rateLimit,omitempty"`
	Plugins     []resource.PluginBinding  `json:"plugins,omitempty"`
}

// UpdateHTTPRouteRequest 定义按乐观锁版本更新 HTTP 路由的请求体。
type UpdateHTTPRouteRequest struct {
	Version     int64                     `json:"version" binding:"required,min=1"`
	DisplayName string                    `json:"displayName"`
	GatewayRefs []resource.GatewayRef     `json:"gatewayRefs" binding:"required"`
	Rules       []resource.HTTPRouteRule  `json:"rules" binding:"required"`
	RateLimit   *resource.RateLimitConfig `json:"rateLimit,omitempty"`
	Plugins     []resource.PluginBinding  `json:"plugins,omitempty"`
}
