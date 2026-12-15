package api

import (
	"time"

	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
)

// Gateway 描述对外返回的 Gateway 资源。
type Gateway struct {
	Name       string     `json:"name"`
	Namespace  string     `json:"namespace"`
	CreateTime *time.Time `json:"createTime"`
	Version    string     `json:"version"`
	gatewayv1alpha1.GatewaySpec
}

// CreateGatewayRequest 定义创建 Gateway 请求体。
type CreateGatewayRequest = gatewayv1alpha1.GatewaySpec

// UpdateGatewayRequest 定义按乐观锁版本更新 Gateway 的请求体。
type UpdateGatewayRequest struct {
	Version string `json:"version" binding:"required"`
	gatewayv1alpha1.GatewaySpec
}

// ListGatewaysRequest 定义分页查询 Gateway 请求参数。
type ListGatewaysRequest = PageQuery

// GatewayResponse 定义单个 Gateway 响应体。
type GatewayResponse struct {
	Gateway Gateway `json:"gateway"`
}

// ListGatewaysResponse 定义 Gateway 列表响应体。
type ListGatewaysResponse struct {
	Gateways   []Gateway `json:"gateways"`
	TotalCount int64     `json:"totalCount"`
}
