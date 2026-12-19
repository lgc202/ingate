package api

import (
	"time"

	"github.com/lgc202/ingate/internal/controlplane/resource"
)

// ModelRoute 描述对外返回的扁平模型路由资源。
type ModelRoute struct {
	Namespace      string                             `json:"namespace"`
	Name           string                             `json:"name"`
	DisplayName    string                             `json:"displayName"`
	GatewayRefs    []resource.GatewayRef              `json:"gatewayRefs"`
	Rules          []resource.ModelRouteRule          `json:"rules"`
	Authentication *resource.ModelRouteAuthentication `json:"authentication,omitempty"`
	RateLimit      *resource.RateLimitConfig          `json:"rateLimit,omitempty"`
	Plugins        []resource.PluginBinding           `json:"plugins,omitempty"`
	Version        int64                              `json:"version"`
	CreatedAt      *time.Time                         `json:"createdAt"`
	UpdatedAt      *time.Time                         `json:"updatedAt,omitempty"`
}

// CreateModelRouteRequest 定义创建模型路由请求体。
type CreateModelRouteRequest struct {
	Name           string                             `json:"name,omitempty"`
	DisplayName    string                             `json:"displayName"`
	GatewayRefs    []resource.GatewayRef              `json:"gatewayRefs" binding:"required"`
	Rules          []resource.ModelRouteRule          `json:"rules" binding:"required"`
	Authentication *resource.ModelRouteAuthentication `json:"authentication,omitempty"`
	RateLimit      *resource.RateLimitConfig          `json:"rateLimit,omitempty"`
	Plugins        []resource.PluginBinding           `json:"plugins,omitempty"`
}

// UpdateModelRouteRequest 定义按乐观锁版本更新模型路由的请求体。
type UpdateModelRouteRequest struct {
	Version        int64                              `json:"version" binding:"required,min=1"`
	DisplayName    string                             `json:"displayName"`
	GatewayRefs    []resource.GatewayRef              `json:"gatewayRefs" binding:"required"`
	Rules          []resource.ModelRouteRule          `json:"rules" binding:"required"`
	Authentication *resource.ModelRouteAuthentication `json:"authentication,omitempty"`
	RateLimit      *resource.RateLimitConfig          `json:"rateLimit,omitempty"`
	Plugins        []resource.PluginBinding           `json:"plugins,omitempty"`
}
