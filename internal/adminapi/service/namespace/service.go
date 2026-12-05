// Package namespace 管理声明式 API Server 中的原生 Namespace。
package namespace

import (
	"context"
	"errors"
	"fmt"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/lgc202/ingate/internal/adminapi/repository"
)

var (
	// ErrInvalidArgument 表示命名空间参数或原生校验约束不合法。
	ErrInvalidArgument = errors.New("invalid namespace argument")
	// ErrAlreadyExists 表示同名命名空间已存在。
	ErrAlreadyExists = errors.New("namespace already exists")
)

// CreateParams 保存创建 Namespace 所需的参数，结构约束由协议入口校验。
type CreateParams struct {
	Name string
}

// ListParams 保存协议边界已补齐默认值的原生游标分页参数。
type ListParams struct {
	PageSize  int32
	PageToken string
}

// Service 实现 Namespace 的创建与游标分页查询。
type Service struct {
	namespaces *repository.Namespace
}

// New 创建 Namespace Service。
func New(namespaces *repository.Namespace) *Service {
	return &Service{namespaces: namespaces}
}

// Create 创建指定名称的原生 Namespace。
func (s *Service) Create(ctx context.Context, params CreateParams) (repository.NamespaceInfo, error) {
	namespace := &corev1.Namespace{
		ObjectMeta: metav1.ObjectMeta{
			Name: params.Name,
		},
	}

	created, err := s.namespaces.Create(ctx, namespace)
	if err != nil {
		return repository.NamespaceInfo{}, translateRepositoryError(err)
	}

	return created, nil
}

// List 返回当前游标页的 Namespace 及下一页游标。
func (s *Service) List(ctx context.Context, params ListParams) (repository.NamespacePage, error) {
	page, err := s.namespaces.List(ctx, repository.NamespaceListParams{
		PageSize:  params.PageSize,
		PageToken: params.PageToken,
	})
	if err != nil {
		return repository.NamespacePage{}, translateRepositoryError(err)
	}

	return page, nil
}

func translateRepositoryError(err error) error {
	switch {
	case errors.Is(err, repository.ErrInvalid):
		return fmt.Errorf("%w: %w", ErrInvalidArgument, err)
	case errors.Is(err, repository.ErrAlreadyExists):
		return fmt.Errorf("%w: %w", ErrAlreadyExists, err)
	default:
		return err
	}
}
