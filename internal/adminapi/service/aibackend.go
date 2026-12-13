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
	aiBackends  *store.AIBackend
	backends    *store.Backend
	credentials *store.Credential
}

// NewAIBackend 创建模型服务业务对象。
func NewAIBackend(aiBackends *store.AIBackend, backends *store.Backend, credentials *store.Credential) *AIBackend {
	return &AIBackend{
		CRUD:        NewCRUD[gatewayv1alpha1.AIBackendSpec](aiBackends, "aibackend"),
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
	item, err := s.CRUD.Get(ctx, namespace, name)
	if err != nil {
		return UpstreamInfo[gatewayv1alpha1.AIBackendSpec]{}, err
	}

	result := UpstreamInfo[gatewayv1alpha1.AIBackendSpec]{Resource: item}
	if !includeSummary {
		return result, nil
	}

	backend, err := loadSingleBackend(ctx, s.backends, namespace, item.Spec.BackendRef.Name)
	if err != nil {
		return UpstreamInfo[gatewayv1alpha1.AIBackendSpec]{}, err
	}

	result.Backend = backend
	if item.Spec.SecurityPolicy == nil {
		return result, nil
	}

	observation, err := s.aiBackends.GetObservation(ctx, namespace, item.Name)
	if err != nil && !errors.Is(err, errno.ErrNotFound) {
		return UpstreamInfo[gatewayv1alpha1.AIBackendSpec]{}, err
	}

	credential, err := loadSingleCredential(ctx, s.credentials, namespace, item.Spec.SecurityPolicy)
	if err != nil {
		return UpstreamInfo[gatewayv1alpha1.AIBackendSpec]{}, err
	}

	result.CredentialSummary = credentialSummary(item.Spec.SecurityPolicy, observation, credential)

	return result, nil
}

// List 分页列出 AIBackend，按需批量聚合关联网络后端与上游凭据摘要。
func (s *AIBackend) List(
	ctx context.Context,
	params UpstreamListParams,
) (types.Page[UpstreamInfo[gatewayv1alpha1.AIBackendSpec]], error) {
	page, err := s.CRUD.List(ctx, params.ListParams)
	if err != nil {
		return types.Page[UpstreamInfo[gatewayv1alpha1.AIBackendSpec]]{}, err
	}

	items := make([]UpstreamInfo[gatewayv1alpha1.AIBackendSpec], len(page.Items))
	for i, item := range page.Items {
		items[i].Resource = item
	}

	if params.IncludeSummary && len(items) > 0 {
		if err := s.enrichBatch(ctx, params.Namespace, items); err != nil {
			return types.Page[UpstreamInfo[gatewayv1alpha1.AIBackendSpec]]{}, err
		}
	}

	return types.Page[UpstreamInfo[gatewayv1alpha1.AIBackendSpec]]{
		Items:         items,
		TotalCount:    page.TotalCount,
		NextPageToken: page.NextPageToken,
	}, nil
}

// DiscoverModels 实时探测上游 GET <prefix>/models 列表，不持久化也不暴露凭据原文。
func (s *AIBackend) DiscoverModels(ctx context.Context, namespace, name string) ([]discovery.Model, error) {
	aiBackend, err := s.aiBackends.GetFromAPI(ctx, namespace, name)
	if err != nil {
		return nil, err
	}

	if !aiBackend.DeletionTimestamp.IsZero() {
		return nil, fmt.Errorf("%w: model backend is being deleted", ErrDiscoveryUnavailable)
	}

	backend, err := loadDiscoverableBackend(ctx, s.backends, namespace, aiBackend.Spec.BackendRef.Name)
	if err != nil {
		return nil, err
	}

	auth, err := resolveUpstreamAuth(ctx, s.credentials, namespace, aiBackend.Spec.SecurityPolicy)
	if errors.Is(err, errCredentialUnavailable) {
		return nil, fmt.Errorf("%w: %w", ErrDiscoveryAuthFailed, err)
	}

	if err != nil {
		return nil, err
	}

	models, err := discovery.DiscoverModels(ctx, aiBackend.Spec.Schema, backend.Spec, auth.header, auth.value)
	switch {
	case errors.Is(err, discovery.ErrUnauthorized):
		return nil, fmt.Errorf("%w: %w", ErrDiscoveryAuthFailed, err)
	case errors.Is(err, discovery.ErrFailed):
		return nil, fmt.Errorf("%w: %w", ErrDiscoveryFailed, err)
	case err != nil:
		return nil, err
	}

	return models, nil
}

func (s *AIBackend) enrichBatch(
	ctx context.Context,
	namespace string,
	items []UpstreamInfo[gatewayv1alpha1.AIBackendSpec],
) error {
	backendNames := make([]string, len(items))
	var hasPolicy, hasCredential bool
	for i, item := range items {
		backendNames[i] = item.Spec.BackendRef.Name
		hasPolicy = hasPolicy || item.Spec.SecurityPolicy != nil
		hasCredential = hasCredential || credentialName(item.Spec.SecurityPolicy) != ""
	}

	backends, err := s.backends.GetByNames(ctx, namespace, backendNames)
	if err != nil {
		return err
	}

	var observations map[string]store.UpstreamObservation
	if hasPolicy {
		observations, err = s.aiBackends.ListObservations(ctx, namespace)
		if err != nil {
			return err
		}
	}

	var credentials map[string]types.Credential
	if hasCredential {
		credentials, err = s.credentials.ListMetadataByName(ctx, namespace)
		if err != nil {
			return err
		}
	}

	for i, item := range items {
		items[i].Backend = backendSummary(backends, item.Spec.BackendRef.Name)
		items[i].CredentialSummary = credentialSummary(
			item.Spec.SecurityPolicy,
			observations[item.Name],
			credentials[credentialName(item.Spec.SecurityPolicy)],
		)
	}

	return nil
}
