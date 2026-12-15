package api

import (
	"time"

	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
)

// MCPRoute 描述对外返回的 MCPRoute 资源。
type MCPRoute struct {
	Name       string     `json:"name"`
	Namespace  string     `json:"namespace"`
	CreateTime *time.Time `json:"createTime"`
	Version    string     `json:"version"`
	gatewayv1alpha1.MCPRouteSpec
}

// CreateMCPRouteRequest 定义创建 MCPRoute 请求体。
type CreateMCPRouteRequest = gatewayv1alpha1.MCPRouteSpec

// UpdateMCPRouteRequest 定义按乐观锁版本更新 MCPRoute 的请求体。
type UpdateMCPRouteRequest struct {
	Version string `json:"version" binding:"required"`
	gatewayv1alpha1.MCPRouteSpec
}

// ListMCPRoutesRequest 定义分页查询 MCPRoute 请求参数。
type ListMCPRoutesRequest = RoutePageQuery

// MCPRouteResponse 定义单个 MCPRoute 响应体。
type MCPRouteResponse struct {
	Route MCPRoute `json:"route"`
}

// ListMCPRoutesResponse 定义 MCPRoute 列表响应体。
type ListMCPRoutesResponse struct {
	Routes     []MCPRoute `json:"routes"`
	TotalCount int64      `json:"totalCount"`
}
