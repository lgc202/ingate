package service

import (
	"context"

	"github.com/lgc202/ingate/internal/adminapi/errno"
	"github.com/lgc202/ingate/internal/adminapi/store"
	"github.com/lgc202/ingate/internal/adminapi/types"
)

// Namespace 管理声明式 API Server 中的原生 Namespace。
type Namespace struct {
	namespaces *store.Namespace
}

// NewNamespace 创建 Namespace 服务。
func NewNamespace(namespaces *store.Namespace) *Namespace {
	return &Namespace{namespaces: namespaces}
}

// Create 创建指定名称的原生 Namespace。
func (s *Namespace) Create(ctx context.Context, name string) (types.Namespace, error) {
	item, err := s.namespaces.Create(ctx, name)

	return item, errno.Namespace.From(err)
}

// List 返回当前游标页的 Namespace 及下一页游标。
func (s *Namespace) List(ctx context.Context, params types.CursorParams) (types.Page[types.Namespace], error) {
	page, err := s.namespaces.List(ctx, params.WithDefaultPagination())

	return page, errno.Namespace.From(err)
}
