// Package resource provides shared CRUD behavior and error translation for namespaced API resources.
package resource

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"strings"

	"github.com/lgc202/ingate/internal/adminapi/repository"
)

var (
	// ErrInvalidArgument 表示资源参数或校验约束不合法。
	ErrInvalidArgument = errors.New("invalid argument")
	// ErrAlreadyExists 表示同名资源或技术标识已存在。
	ErrAlreadyExists = errors.New("already exists")
	// ErrNotFound 表示指定资源不存在。
	ErrNotFound = errors.New("not found")
	// ErrConflict 表示资源版本已发生变化。
	ErrConflict = errors.New("version conflict")
)

type (
	// Resource is the shared projected view of a namespaced gateway resource.
	Resource[S any] = repository.Resource[S]
	// Page is a page of resource views.
	Page[T any] = repository.Page[T]
	// ListParams holds pagination and display-name filters.
	ListParams = repository.ResourceListParams
	// ConsumerListParams holds consumer pagination and name filters.
	ConsumerListParams = repository.ConsumerListParams
	// HTTPRouteListParams holds HTTPRoute pagination and reference filters.
	HTTPRouteListParams = repository.HTTPRouteListParams
	// ModelRouteListParams holds ModelRoute pagination and reference filters.
	ModelRouteListParams = repository.ModelRouteListParams
	// MCPRouteListParams holds MCPRoute pagination and reference filters.
	MCPRouteListParams = repository.MCPRouteListParams
)

// Store is the common repository contract for namespaced API resources.
type Store[S, F any] interface {
	Create(context.Context, string, string, S) (Resource[S], error)
	Get(context.Context, string, string) (Resource[S], error)
	List(context.Context, F) (Page[Resource[S]], error)
	Update(context.Context, string, string, string, S) (Resource[S], error)
	Delete(context.Context, string, string) error
}

type pagedFilter[F any] interface {
	WithDefaultPagination() F
}

// CRUD contains the shared service behavior for a projected API resource.
type CRUD[S any, F pagedFilter[F]] struct {
	store  Store[S, F]
	prefix string
}

// NewCRUD configures resource naming, pagination, and repository error translation.
func NewCRUD[S any, F pagedFilter[F]](store Store[S, F], prefix string) *CRUD[S, F] {
	return &CRUD[S, F]{store: store, prefix: prefix}
}

// Create generates a resource name and delegates creation to the repository.
func (c *CRUD[S, F]) Create(ctx context.Context, namespace string, spec S) (Resource[S], error) {
	created, err := c.store.Create(ctx, namespace, c.prefix+"-"+strings.ToLower(rand.Text()), spec)
	if err != nil {
		return Resource[S]{}, Translate(err)
	}

	return created, nil
}

// Get reads a resource and translates repository errors.
func (c *CRUD[S, F]) Get(ctx context.Context, namespace, name string) (Resource[S], error) {
	item, err := c.store.Get(ctx, namespace, name)
	if err != nil {
		return Resource[S]{}, Translate(err)
	}

	return item, nil
}

// List applies default pagination and translates repository errors.
func (c *CRUD[S, F]) List(ctx context.Context, filter F) (Page[Resource[S]], error) {
	filter = filter.WithDefaultPagination()

	page, err := c.store.List(ctx, filter)
	if err != nil {
		return Page[Resource[S]]{}, Translate(err)
	}

	return page, nil
}

// Update replaces a resource spec at the caller's observed version.
func (c *CRUD[S, F]) Update(ctx context.Context, namespace, name, version string, spec S) (Resource[S], error) {
	updated, err := c.store.Update(ctx, namespace, name, version, spec)
	if err != nil {
		return Resource[S]{}, Translate(err)
	}

	return updated, nil
}

// Delete removes a resource and translates repository errors.
func (c *CRUD[S, F]) Delete(ctx context.Context, namespace, name string) error {
	return Translate(c.store.Delete(ctx, namespace, name))
}

// Translate maps repository resource failures to the shared service contract.
func Translate(err error) error {
	switch {
	case errors.Is(err, repository.ErrInvalid):
		return fmt.Errorf("%w: %w", ErrInvalidArgument, err)
	case errors.Is(err, repository.ErrAlreadyExists):
		return fmt.Errorf("%w: %w", ErrAlreadyExists, err)
	case errors.Is(err, repository.ErrNotFound):
		return fmt.Errorf("%w: %w", ErrNotFound, err)
	case errors.Is(err, repository.ErrConflict):
		return fmt.Errorf("%w: %w", ErrConflict, err)
	default:
		return err
	}
}
