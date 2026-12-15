package api

import "time"

// ConsumerKey 描述对外返回的调用密钥元数据，不包含密钥原文或哈希。
type ConsumerKey struct {
	Namespace    string     `json:"namespace"`
	Name         string     `json:"name"`
	DisplayName  string     `json:"displayName"`
	KeyPrefix    string     `json:"keyPrefix"`
	Disabled     bool       `json:"disabled"`
	ExpiresAt    *time.Time `json:"expiresAt"`
	CreateTime   *time.Time `json:"createTime"`
	Version      string     `json:"version"`
	ConsumerName string     `json:"consumerName"`
}

// CreateConsumerKeyRequest 定义创建调用密钥请求体。
type CreateConsumerKeyRequest struct {
	DisplayName  string     `json:"displayName" binding:"max=128"`
	ExpiresAt    *time.Time `json:"expiresAt,omitempty"`
	Disabled     bool       `json:"disabled"`
	ConsumerName string     `json:"consumerName" binding:"required"`
}

// CreateConsumerKeyResponse 定义创建调用密钥响应体，包含一次性返回的明文密钥。
type CreateConsumerKeyResponse struct {
	ConsumerKey  ConsumerKey `json:"consumerKey"`
	PlaintextKey string      `json:"plaintextKey"`
}

// UpdateConsumerKeyRequest 定义按乐观锁版本更新调用密钥的请求体。
type UpdateConsumerKeyRequest struct {
	Version     string     `json:"version" binding:"required"`
	DisplayName string     `json:"displayName" binding:"max=128"`
	ExpiresAt   *time.Time `json:"expiresAt,omitempty"`
	Disabled    bool       `json:"disabled"`
}

// ListConsumerKeysRequest 定义游标分页查询调用密钥的查询参数。
type ListConsumerKeysRequest struct {
	CursorQuery
	ConsumerName string `form:"consumerName"`
}

// ConsumerKeyResponse 定义单个调用密钥元数据响应体。
type ConsumerKeyResponse struct {
	ConsumerKey ConsumerKey `json:"consumerKey"`
}

// ListConsumerKeysResponse 定义调用密钥列表响应体。
type ListConsumerKeysResponse struct {
	ConsumerKeys  []ConsumerKey `json:"consumerKeys"`
	NextPageToken string        `json:"nextPageToken"`
}
