package service

import (
	"context"
	"crypto/rand"
	"strings"

	"github.com/lgc202/ingate/internal/adminapi/errno"
	"github.com/lgc202/ingate/internal/adminapi/types"
)

// ResourceStore 定义通用名称空间资源的存储契约。
type ResourceStore[S, F any] interface {
	Create(context.Context, string, string, S) (types.Resource[S], error)
	Get(context.Context, string, string) (types.Resource[S], error)
	List(context.Context, F) (types.Page[types.Resource[S]], error)
	Update(context.Context, string, string, string, S) (types.Resource[S], error)
	Delete(context.Context, string, string) error
}

type pagedFilter[F any] interface {
	WithDefaultPagination() F
}

// CRUD 封装名称空间资源的通用创建、分页查询、更新与删除逻辑，并统一映射资源业务错误码。
type CRUD[S any, F pagedFilter[F]] struct {
	store  ResourceStore[S, F]
	prefix string
	errMap errno.Resource
}

// NewCRUD 创建通用资源业务服务。
func NewCRUD[S any, F pagedFilter[F]](store ResourceStore[S, F], prefix string, errMap errno.Resource) *CRUD[S, F] {
	return &CRUD[S, F]{store: store, prefix: prefix, errMap: errMap}
}

// Create 生成稳定资源标识并持久化资源。
func (c *CRUD[S, F]) Create(ctx context.Context, namespace string, spec S) (types.Resource[S], error) {
	item, err := c.store.Create(ctx, namespace, c.prefix+"-"+strings.ToLower(rand.Text()), spec)

	return item, c.errMap.From(err)
}

// Get 读取单个资源。
func (c *CRUD[S, F]) Get(ctx context.Context, namespace, name string) (types.Resource[S], error) {
	item, err := c.store.Get(ctx, namespace, name)

	return item, c.errMap.From(err)
}

// List 补齐默认分页条件并列出资源。
func (c *CRUD[S, F]) List(ctx context.Context, filter F) (types.Page[types.Resource[S]], error) {
	page, err := c.store.List(ctx, filter.WithDefaultPagination())

	return page, c.errMap.From(err)
}

// Update 按读取版本完整替换资源 Spec。
func (c *CRUD[S, F]) Update(ctx context.Context, namespace, name, version string, spec S) (types.Resource[S], error) {
	item, err := c.store.Update(ctx, namespace, name, version, spec)

	return item, c.errMap.From(err)
}

// Delete 删除指定资源。
func (c *CRUD[S, F]) Delete(ctx context.Context, namespace, name string) error {
	return c.errMap.From(c.store.Delete(ctx, namespace, name))
}
