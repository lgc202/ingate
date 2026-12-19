package api

import "time"

// Namespace 描述逻辑租户与资源隔离边界。
type Namespace struct {
	Name      string     `json:"name"`
	Version   int64      `json:"version"`
	CreatedAt *time.Time `json:"createdAt"`
	UpdatedAt *time.Time `json:"updatedAt,omitempty"`
}

// CreateNamespaceRequest 定义创建命名空间请求体。
type CreateNamespaceRequest struct {
	Name string `json:"name" binding:"required"`
}

// ListNamespacesRequest 定义分页查询命名空间的查询参数。
type ListNamespacesRequest = PageQuery
