package api

import "time"

// ConsumerKey 描述对外返回的调用密钥元数据，不包含密钥原文或哈希。
type ConsumerKey struct {
	Namespace   string     `json:"namespace"`
	Name        string     `json:"name"`
	DisplayName string     `json:"displayName"`
	Consumer    string     `json:"consumer"`
	KeyPrefix   string     `json:"keyPrefix"`
	Enabled     bool       `json:"enabled"`
	ExpiresAt   *time.Time `json:"expiresAt,omitempty"`
	Version     int64      `json:"version"`
	CreatedAt   *time.Time `json:"createdAt"`
	UpdatedAt   *time.Time `json:"updatedAt,omitempty"`
}

// CreateConsumerKeyRequest 定义创建调用密钥请求体（enabled 省略时默认为 true）。
type CreateConsumerKeyRequest struct {
	Name        string     `json:"name,omitempty"`
	DisplayName string     `json:"displayName" binding:"max=128"`
	Consumer    string     `json:"consumer" binding:"required"`
	Enabled     *bool      `json:"enabled,omitempty"`
	ExpiresAt   *time.Time `json:"expiresAt,omitempty"`
}

// CreateConsumerKeyResponse 定义创建调用密钥扁平响应体，包含一次性返回的明文密钥。
type CreateConsumerKeyResponse struct {
	ConsumerKey
	PlaintextKey string `json:"plaintextKey"`
}

// UpdateConsumerKeyRequest 定义按乐观锁版本更新调用密钥的请求体。
type UpdateConsumerKeyRequest struct {
	Version     int64      `json:"version" binding:"required,min=1"`
	DisplayName string     `json:"displayName" binding:"max=128"`
	Enabled     bool       `json:"enabled"`
	ExpiresAt   *time.Time `json:"expiresAt,omitempty"`
}

// ListConsumerKeysRequest 定义分页与调用方筛选查询参数。
type ListConsumerKeysRequest struct {
	PageQuery
	Consumer string `form:"consumer"`
}
