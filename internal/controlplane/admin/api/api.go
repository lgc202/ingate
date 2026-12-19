// Package api 定义 Admin API 对外的 HTTP Request / Response 契约类型。
//
// 本包只承载传输层 JSON / Query 结构体与绑定校验标签，不包含业务逻辑、Gin 依赖或存储模型。
package api

import (
	"errors"

	"github.com/lgc202/ingate/internal/controlplane/resource"
)

// HealthResponse 描述服务存活探针响应体。
type HealthResponse struct {
	Status string `json:"status"`
}

// PageQuery 定义所有 PostgreSQL 集合统一的页码分页与关键词检索参数。
type PageQuery struct {
	Page     int    `form:"page" binding:"min=0,max=10000"`
	PageSize int    `form:"pageSize" binding:"min=0,max=200"`
	Q        string `form:"q"`
}

// RoutePageQuery 定义路由列表的页码分页与网关/后端筛选查询参数。
type RoutePageQuery struct {
	PageQuery
	Gateway string `form:"gateway"`
	Backend string `form:"backend"`
}

// PageResponse 定义所有 PostgreSQL 集合统一的页码分页响应体。
type PageResponse[T any] struct {
	Items    []T   `json:"items"`
	Total    int64 `json:"total"`
	Page     int   `json:"page"`
	PageSize int   `json:"pageSize"`
}

// NewPageResponse 构造统一分页响应，确保空列表始终序列化为 [] 而非 null。
func NewPageResponse[T any](items []T, total int64, page, pageSize int) *PageResponse[T] {
	if items == nil {
		items = []T{}
	}

	return &PageResponse[T]{
		Items:    items,
		Total:    total,
		Page:     page,
		PageSize: pageSize,
	}
}

// UpstreamAuthInput 允许在创建 AI/MCP 上游时引用已有凭据，或通过只写 inlineApiKey 在单事务内自动创建受管凭据。
type UpstreamAuthInput struct {
	Type         resource.UpstreamAuthType `json:"type,omitempty"`
	Credential   string                    `json:"credential,omitempty"`
	InlineAPIKey string                    `json:"inlineApiKey,omitempty"`
	Header       string                    `json:"header,omitempty"`
	Prefix       *string                   `json:"prefix,omitempty"`
}

// Validate 校验 credential 与 inlineApiKey 必须且只能提供其一。
func (a *UpstreamAuthInput) Validate() error {
	if a == nil {
		return nil
	}

	if a.Type != "" && a.Type != resource.UpstreamAuthTypeAPIKey {
		return errors.New("auth.type must be api_key")
	}

	if (a.Credential != "") == (a.InlineAPIKey != "") {
		return errors.New("auth requires exactly one of credential or inlineApiKey")
	}

	if a.InlineAPIKey != "" {
		return resource.ValidateAPIKeyValue(a.InlineAPIKey)
	}

	return nil
}
