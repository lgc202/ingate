package service

import (
	"context"
	"errors"
	"fmt"

	"github.com/lgc202/ingate/internal/adminapi/discovery"
	"github.com/lgc202/ingate/internal/adminapi/errno"
	"github.com/lgc202/ingate/internal/adminapi/store"
	"github.com/lgc202/ingate/internal/adminapi/types"
	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
)

// AIBackend 实现模型服务管理用例、上游摘要聚合与 OpenAI 模型探测。
type AIBackend struct {
	*CRUD[gatewayv1alpha1.AIBackendSpec, types.ListParams]
	summary     upstreamSummaryReader[gatewayv1alpha1.AIBackendSpec]
	aiBackends  *store.AIBackend
	backends    *store.Backend
	credentials *store.Credential
}

// NewAIBackend 创建模型服务业务对象。
func NewAIBackend(aiBackends *store.AIBackend, backends *store.Backend, credentials *store.Credential) *AIBackend {
	crud := NewCRUD[gatewayv1alpha1.AIBackendSpec](aiBackends, "aibackend", errno.AIBackend)

	return &AIBackend{
		CRUD: crud,
		summary: upstreamSummaryReader[gatewayv1alpha1.AIBackendSpec]{
			crud:        crud,
			observer:    aiBackends,
			backends:    backends,
			credentials: credentials,
			backendName: func(spec gatewayv1alpha1.AIBackendSpec) string { return spec.BackendRef.Name },
			policyOf: func(spec gatewayv1alpha1.AIBackendSpec) *gatewayv1alpha1.UpstreamSecurityPolicy {
				return spec.SecurityPolicy
			},
		},
		aiBackends:  aiBackends,
		backends:    backends,
		credentials: credentials,
	}
}

// Get 读取指定 AIBackend，按需聚合关联网络后端与上游凭据摘要。
func (s *AIBackend) Get(
	ctx context.Context,
	namespace, name string,
	includeSummary bool,
) (UpstreamInfo[gatewayv1alpha1.AIBackendSpec], error) {
	return s.summary.get(ctx, namespace, name, includeSummary)
}

// List 分页列出 AIBackend，按需批量聚合关联网络后端与上游凭据摘要。
func (s *AIBackend) List(
	ctx context.Context,
	params UpstreamListParams,
) (types.Page[UpstreamInfo[gatewayv1alpha1.AIBackendSpec]], error) {
	return s.summary.list(ctx, params)
}

// DiscoverModels 实时探测上游 GET <prefix>/models 列表，不持久化也不暴露凭据原文。
func (s *AIBackend) DiscoverModels(ctx context.Context, namespace, name string) ([]discovery.Model, error) {
	aiBackend, err := s.aiBackends.GetFromAPI(ctx, namespace, name)
	if err != nil {
		return nil, errno.AIBackend.From(err)
	}

	if !aiBackend.DeletionTimestamp.IsZero() {
		return nil, errno.AIBackendDiscoveryUnavailable.WithCause(fmt.Errorf("%w: model backend is being deleted", ErrDiscoveryUnavailable))
	}

	backend, err := loadDiscoverableBackend(ctx, s.backends, namespace, aiBackend.Spec.BackendRef.Name)
	if err != nil {
		return nil, mapAIBackendDiscoveryError(err)
	}

	auth, err := resolveUpstreamAuth(ctx, s.credentials, namespace, aiBackend.Spec.SecurityPolicy)
	if errors.Is(err, errCredentialUnavailable) {
		return nil, errno.AIBackendDiscoveryAuthFailed.WithCause(fmt.Errorf("%w: %w", ErrDiscoveryAuthFailed, err))
	}

	if err != nil {
		return nil, mapAIBackendDiscoveryError(err)
	}

	models, err := discovery.DiscoverModels(ctx, aiBackend.Spec.Schema, backend.Spec, auth.header, auth.value)
	switch {
	case errors.Is(err, discovery.ErrUnauthorized):
		return nil, errno.AIBackendDiscoveryAuthFailed.WithCause(fmt.Errorf("%w: %w", ErrDiscoveryAuthFailed, err))
	case errors.Is(err, discovery.ErrFailed):
		return nil, errno.AIBackendDiscoveryFailed.WithCause(fmt.Errorf("%w: %w", ErrDiscoveryFailed, err))
	case err != nil:
		return nil, mapAIBackendDiscoveryError(err)
	}

	return models, nil
}

func mapAIBackendDiscoveryError(err error) error {
	switch {
	case errors.Is(err, ErrDiscoveryUnavailable):
		return errno.AIBackendDiscoveryUnavailable.WithCause(err)
	case errors.Is(err, ErrDiscoveryAuthFailed):
		return errno.AIBackendDiscoveryAuthFailed.WithCause(err)
	case errors.Is(err, ErrDiscoveryFailed):
		return errno.AIBackendDiscoveryFailed.WithCause(err)
	default:
		return errno.AIBackend.From(err)
	}
}
