// Package backendsecuritypolicy 管理模型服务与上游凭据的原生认证策略。
package backendsecuritypolicy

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
	// ErrInvalidArgument 表示策略未通过原生 API Server 校验。
	ErrInvalidArgument = errors.New("invalid backend security policy argument")
	// ErrAlreadyExists 表示生成的策略标识已存在。
	ErrAlreadyExists = errors.New("backend security policy already exists")
	// ErrNotFound 表示指定策略不存在。
	ErrNotFound = errors.New("backend security policy not found")
	// ErrConflict 表示调用方读取的策略版本已失效。
	ErrConflict = errors.New("backend security policy version conflict")
)

// CreateParams 保存目标空间和原生策略配置，结构约束由入站边界校验。
type CreateParams struct {
	Namespace string
	Spec      gatewayv1alpha1.BackendSecurityPolicySpec
}

// UpdateParams 保存完整 Spec 和调用方读取到的版本。
type UpdateParams struct {
	Namespace string
	Name      string
	Version   string
	Spec      gatewayv1alpha1.BackendSecurityPolicySpec
}

// ListParams 保存已由协议边界补齐默认值的分页参数。
type ListParams struct {
	Namespace string
	PageSize  int32
	PageToken string
}

// Service 保存策略期望状态，引用解析与冲突裁决由 Controller 完成。
type Service struct {
	policies *repository.BackendSecurityPolicy
}

// New 创建策略 Service。
func New(policies *repository.BackendSecurityPolicy) *Service {
	return &Service{policies: policies}
}

// Create 生成稳定策略名称，并保存同 Namespace 的目标与凭据引用。
func (s *Service) Create(
	ctx context.Context,
	params CreateParams,
) (repository.BackendSecurityPolicyInfo, error) {
	policy := &gatewayv1alpha1.BackendSecurityPolicy{
		ObjectMeta: metav1.ObjectMeta{
			Namespace: params.Namespace,
			Name:      "backendsecuritypolicy-" + strings.ToLower(rand.Text()),
		},
		Spec: params.Spec,
	}

	created, err := s.policies.Create(ctx, policy)
	if err != nil {
		return repository.BackendSecurityPolicyInfo{}, translateRepositoryError(err)
	}

	return created, nil
}

// Get 返回配置及只读观测结果。
func (s *Service) Get(
	ctx context.Context,
	namespace, name string,
) (repository.BackendSecurityPolicyInfo, error) {
	policy, err := s.policies.Get(ctx, namespace, name)
	if err != nil {
		return repository.BackendSecurityPolicyInfo{}, translateRepositoryError(err)
	}

	return policy, nil
}

// List 返回指定 Namespace 的一页策略。
func (s *Service) List(
	ctx context.Context,
	params ListParams,
) (repository.BackendSecurityPolicyPage, error) {
	page, err := s.policies.List(ctx, repository.BackendSecurityPolicyListParams{
		Namespace: params.Namespace,
		PageSize:  params.PageSize,
		PageToken: params.PageToken,
	})
	if err != nil {
		return repository.BackendSecurityPolicyPage{}, translateRepositoryError(err)
	}

	return page, nil
}

// Update 完整替换可写 Spec，保留 API Server 维护的资源身份和状态。
func (s *Service) Update(
	ctx context.Context,
	params UpdateParams,
) (repository.BackendSecurityPolicyInfo, error) {
	policy := &gatewayv1alpha1.BackendSecurityPolicy{
		ObjectMeta: metav1.ObjectMeta{
			Namespace:       params.Namespace,
			Name:            params.Name,
			ResourceVersion: params.Version,
		},
		Spec: params.Spec,
	}

	updated, err := s.policies.Update(ctx, policy)
	if err != nil {
		return repository.BackendSecurityPolicyInfo{}, translateRepositoryError(err)
	}

	return updated, nil
}

// Delete 显式取消指定策略的认证配置。
func (s *Service) Delete(ctx context.Context, namespace, name string) error {
	return translateRepositoryError(s.policies.Delete(ctx, namespace, name))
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
