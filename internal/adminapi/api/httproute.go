package api

import (
	"time"

	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
)

// HTTPRoute 描述对外返回的 HTTPRoute 资源。
type HTTPRoute struct {
	Name       string     `json:"name"`
	Namespace  string     `json:"namespace"`
	CreateTime *time.Time `json:"createTime"`
	Version    string     `json:"version"`
	gatewayv1alpha1.HTTPRouteSpec
}

// CreateHTTPRouteRequest 定义创建 HTTPRoute 请求体。
type CreateHTTPRouteRequest = gatewayv1alpha1.HTTPRouteSpec

// UpdateHTTPRouteRequest 定义按乐观锁版本更新 HTTPRoute 的请求体。
type UpdateHTTPRouteRequest struct {
	Version string `json:"version" binding:"required"`
	gatewayv1alpha1.HTTPRouteSpec
}

// ListHTTPRoutesRequest 定义分页查询 HTTPRoute 请求参数。
type ListHTTPRoutesRequest = RoutePageQuery

// HTTPRouteResponse 定义单个 HTTPRoute 响应体。
type HTTPRouteResponse struct {
	Route HTTPRoute `json:"route"`
}

// ListHTTPRoutesResponse 定义 HTTPRoute 列表响应体。
type ListHTTPRoutesResponse struct {
	Routes     []HTTPRoute `json:"routes"`
	TotalCount int64       `json:"totalCount"`
}
