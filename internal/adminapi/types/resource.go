// Package types 定义 Admin API 各层共享的数据实体与查询分页类型，不依赖存储或传输框架。
package types

import "time"

const defaultPageSize int32 = 50

// Resource 是带元数据的名称空间声明式资源视图。
type Resource[S any] struct {
	Namespace   string
	Name        string
	Version     string
	CreateTime  time.Time
	UID         string
	Terminating bool
	Spec        S
}

// Page 保存分页结果（页码分页使用 TotalCount，游标分页使用 NextPageToken）。
type Page[T any] struct {
	Items         []T
	TotalCount    int64
	NextPageToken string
}

// ListParams 保存网关或后端列表的页码分页与展示名筛选条件。
type ListParams struct {
	Namespace   string
	PageSize    int32
	PageNum     int32
	DisplayName string
}

// RouteListParams 保存路由页码分页、展示名、Gateway 和后端筛选条件。
type RouteListParams struct {
	Namespace   string
	PageSize    int32
	PageNum     int32
	DisplayName string
	GatewayName string
	BackendName string
}

// CursorParams 保存 API Server 原生游标分页参数。
type CursorParams struct {
	Namespace string
	PageSize  int32
	PageToken string
}

// Namespace 保存命名空间元数据。
type Namespace struct {
	Name       string
	Phase      string
	CreateTime time.Time
	Version    string
}

// WithDefaultPagination 补齐默认页大小与页码。
func (p ListParams) WithDefaultPagination() ListParams {
	if p.PageSize == 0 {
		p.PageSize = defaultPageSize
	}

	if p.PageNum == 0 {
		p.PageNum = 1
	}

	return p
}

// WithDefaultPagination 补齐默认页大小与页码。
func (p RouteListParams) WithDefaultPagination() RouteListParams {
	if p.PageSize == 0 {
		p.PageSize = defaultPageSize
	}

	if p.PageNum == 0 {
		p.PageNum = 1
	}

	return p
}

// WithDefaultPagination 补齐默认游标页大小。
func (p CursorParams) WithDefaultPagination() CursorParams {
	if p.PageSize == 0 {
		p.PageSize = defaultPageSize
	}

	return p
}
