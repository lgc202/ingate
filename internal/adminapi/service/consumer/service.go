// Package consumer 管理下游调用方。
package consumer

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"strings"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/lgc202/ingate/internal/adminapi/repository"
	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
)

var (
	// ErrInvalidArgument 表示调用方参数不合法。
	ErrInvalidArgument = errors.New("invalid consumer argument")
	// ErrAlreadyExists 表示生成的技术标识已存在。
	ErrAlreadyExists = errors.New("consumer already exists")
	// ErrNotFound 表示指定调用方不存在。
	ErrNotFound = errors.New("consumer not found")
	// ErrConflict 表示调用方版本已发生变化。
	ErrConflict = errors.New("consumer version conflict")
)

// CreateParams 保存创建调用方的可配置字段。
type CreateParams struct {
	Namespace   string
	DisplayName string
}

// UpdateParams 保存调用方改名参数。
type UpdateParams struct {
	Namespace   string
	Name        string
	Version     string
	DisplayName string
}

// ListParams 保存协议边界补齐默认值的原生游标分页参数。
type ListParams struct {
	Namespace string
	PageSize  int32
	PageToken string
}

// Service 实现 Consumer 管理用例。
type Service struct {
	consumers *repository.Consumer
}

// New 创建 Consumer Service。
func New(consumers *repository.Consumer) *Service {
	return &Service{consumers: consumers}
}

// Create 为调用方分配稳定的资源名称。
func (s *Service) Create(ctx context.Context, params CreateParams) (repository.ConsumerInfo, error) {
	consumer := &gatewayv1alpha1.Consumer{
		ObjectMeta: metav1.ObjectMeta{
			Namespace: params.Namespace,
			Name:      "consumer-" + strings.ToLower(rand.Text()),
		},
		Spec: gatewayv1alpha1.ConsumerSpec{
			DisplayName: params.DisplayName,
		},
	}

	created, err := s.consumers.Create(ctx, consumer)
	if err != nil {
		return repository.ConsumerInfo{}, translateRepositoryError(err)
	}

	return created, nil
}

// Get 返回指定调用方的元数据。
func (s *Service) Get(ctx context.Context, namespace, name string) (repository.ConsumerInfo, error) {
	consumer, err := s.consumers.Get(ctx, namespace, name)
	if err != nil {
		return repository.ConsumerInfo{}, translateRepositoryError(err)
	}

	return consumer, nil
}

// List 返回当前游标页及下一页游标。
func (s *Service) List(ctx context.Context, params ListParams) (repository.ConsumerPage, error) {
	page, err := s.consumers.List(ctx, repository.ConsumerListParams{
		Namespace: params.Namespace,
		PageSize:  params.PageSize,
		PageToken: params.PageToken,
	})
	if err != nil {
		return repository.ConsumerPage{}, translateRepositoryError(err)
	}

	return page, nil
}

// Update 按版本更新调用方展示名称。
func (s *Service) Update(ctx context.Context, params UpdateParams) (repository.ConsumerInfo, error) {
	consumer := &gatewayv1alpha1.Consumer{
		ObjectMeta: metav1.ObjectMeta{
			Namespace:       params.Namespace,
			Name:            params.Name,
			ResourceVersion: params.Version,
		},
		Spec: gatewayv1alpha1.ConsumerSpec{
			DisplayName: params.DisplayName,
		},
	}

	updated, err := s.consumers.Update(ctx, consumer)
	if err != nil {
		return repository.ConsumerInfo{}, translateRepositoryError(err)
	}

	return updated, nil
}

// Delete 删除指定调用方。
func (s *Service) Delete(ctx context.Context, namespace, name string) error {
	return translateRepositoryError(s.consumers.Delete(ctx, namespace, name))
}

func translateRepositoryError(err error) error {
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
