package api

import (
	"time"

	"github.com/lgc202/ingate/internal/controlplane/resource"
)

// Consumer 描述对外返回的扁平调用方资源。
type Consumer struct {
	Namespace   string                    `json:"namespace"`
	Name        string                    `json:"name"`
	UID         string                    `json:"uid,omitempty"`
	DisplayName string                    `json:"displayName"`
	RateLimit   *resource.RateLimitConfig `json:"rateLimit,omitempty"`
	Version     int64                     `json:"version"`
	CreatedAt   *time.Time                `json:"createdAt"`
	UpdatedAt   *time.Time                `json:"updatedAt,omitempty"`
}

// CreateConsumerRequest 定义创建调用方请求体。
type CreateConsumerRequest struct {
	Name        string                    `json:"name,omitempty"`
	DisplayName string                    `json:"displayName" binding:"required"`
	RateLimit   *resource.RateLimitConfig `json:"rateLimit,omitempty"`
}

// UpdateConsumerRequest 定义按乐观锁版本更新调用方的请求体。
type UpdateConsumerRequest struct {
	Version     int64                     `json:"version" binding:"required,min=1"`
	DisplayName string                    `json:"displayName" binding:"required"`
	RateLimit   *resource.RateLimitConfig `json:"rateLimit,omitempty"`
}
