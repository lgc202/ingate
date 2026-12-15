package api

import (
	"time"

	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
)

// Consumer 描述对外返回的调用方资源。
type Consumer struct {
	Namespace  string     `json:"namespace"`
	Name       string     `json:"name"`
	CreateTime *time.Time `json:"createTime"`
	Version    string     `json:"version"`
	gatewayv1alpha1.ConsumerSpec
}

// CreateConsumerRequest 定义创建调用方请求体。
type CreateConsumerRequest = gatewayv1alpha1.ConsumerSpec

// UpdateConsumerRequest 定义按乐观锁版本更新调用方的请求体。
type UpdateConsumerRequest struct {
	Version string `json:"version" binding:"required"`
	gatewayv1alpha1.ConsumerSpec
}

// ListConsumersRequest 定义游标分页查询调用方请求参数。
type ListConsumersRequest = CursorQuery

// ConsumerResponse 定义单个调用方响应体。
type ConsumerResponse struct {
	Consumer Consumer `json:"consumer"`
}

// ListConsumersResponse 定义调用方列表响应体。
type ListConsumersResponse struct {
	Consumers     []Consumer `json:"consumers"`
	NextPageToken string     `json:"nextPageToken"`
}
