package api

import "time"

// Namespace 描述命名空间资源。
type Namespace struct {
	Name       string     `json:"name"`
	Phase      string     `json:"phase"`
	CreateTime *time.Time `json:"createTime"`
	Version    string     `json:"version"`
}

// CreateNamespaceRequest 定义创建命名空间请求体。
type CreateNamespaceRequest struct {
	Name string `json:"name" binding:"required,max=63"`
}

// ListNamespacesRequest 定义游标分页查询命名空间请求参数。
type ListNamespacesRequest = CursorQuery

// NamespaceResponse 定义单个命名空间响应体。
type NamespaceResponse struct {
	Namespace Namespace `json:"namespace"`
}

// ListNamespacesResponse 定义命名空间列表响应体。
type ListNamespacesResponse struct {
	Namespaces    []Namespace `json:"namespaces"`
	NextPageToken string      `json:"nextPageToken"`
}
