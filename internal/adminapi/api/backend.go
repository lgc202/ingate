package api

import (
	"time"

	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
)

// Backend 描述对外返回的网络后端资源。
type Backend struct {
	Name       string     `json:"name"`
	Namespace  string     `json:"namespace"`
	CreateTime *time.Time `json:"createTime"`
	Version    string     `json:"version"`
	gatewayv1alpha1.BackendSpec
}

// CreateBackendRequest 定义创建网络后端请求体。
type CreateBackendRequest = gatewayv1alpha1.BackendSpec

// UpdateBackendRequest 定义按乐观锁版本更新网络后端的请求体。
type UpdateBackendRequest struct {
	Version string `json:"version" binding:"required"`
	gatewayv1alpha1.BackendSpec
}

// ListBackendsRequest 定义分页查询网络后端请求参数。
type ListBackendsRequest = PageQuery

// BackendResponse 定义单个网络后端响应体。
type BackendResponse struct {
	Backend Backend `json:"backend"`
}

// ListBackendsResponse 定义网络后端列表响应体。
type ListBackendsResponse struct {
	Backends   []Backend `json:"backends"`
	TotalCount int64     `json:"totalCount"`
}
