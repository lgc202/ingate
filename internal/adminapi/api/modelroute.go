package api

import (
	"time"

	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
)

// ModelRoute 描述对外返回的 ModelRoute 资源。
type ModelRoute struct {
	Name       string     `json:"name"`
	Namespace  string     `json:"namespace"`
	CreateTime *time.Time `json:"createTime"`
	Version    string     `json:"version"`
	gatewayv1alpha1.ModelRouteSpec
}

// CreateModelRouteRequest 定义创建 ModelRoute 请求体。
type CreateModelRouteRequest = gatewayv1alpha1.ModelRouteSpec

// UpdateModelRouteRequest 定义按乐观锁版本更新 ModelRoute 的请求体。
type UpdateModelRouteRequest struct {
	Version string `json:"version" binding:"required"`
	gatewayv1alpha1.ModelRouteSpec
}

// ListModelRoutesRequest 定义分页查询 ModelRoute 请求参数。
type ListModelRoutesRequest = RoutePageQuery

// ModelRouteResponse 定义单个 ModelRoute 响应体。
type ModelRouteResponse struct {
	Route ModelRoute `json:"route"`
}

// ListModelRoutesResponse 定义 ModelRoute 列表响应体。
type ListModelRoutesResponse struct {
	Routes     []ModelRoute `json:"routes"`
	TotalCount int64        `json:"totalCount"`
}
