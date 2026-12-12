// Package aibackend 实现模型服务资源的管理用例。
package aibackend

import (
	"context"
	"errors"
	"fmt"

	"github.com/lgc202/ingate/internal/adminapi/repository"
	"github.com/lgc202/ingate/internal/adminapi/service/resource"
	"github.com/lgc202/ingate/internal/adminapi/service/upstream"
	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
)

var (
	// ErrDiscoveryUnavailable 表示模型服务缺少关联的网络后端或上游节点，无法发起探测。
	ErrDiscoveryUnavailable = errors.New("AIBackend model discovery unavailable")
	// ErrDiscoveryAuthFailed 表示上游拒绝了绑定的 API Key 凭据。
	ErrDiscoveryAuthFailed = errors.New("AIBackend upstream authentication failed")
	// ErrDiscoveryFailed 表示探测上游 /models 接口失败或返回了无法解析的响应。
	ErrDiscoveryFailed = errors.New("AIBackend upstream model discovery failed")
)

// Info 保存 AIBackend 及其可选关联摘要。
type Info = repository.AIBackendInfo

// DiscoveredModel 是用于选型的上游模型摘要。
type DiscoveredModel = repository.DiscoveredModel

// ListParams 保存分页、展示名称包含匹配与聚合摘要开关。
type ListParams struct {
	resource.ListParams
	IncludeSummary bool
}

// Service 实现 AIBackend 管理用例及可选的连接与凭据摘要聚合。
type Service struct {
	*resource.CRUD[gatewayv1alpha1.AIBackendSpec, repository.ResourceListParams]
	aiBackends  *repository.AIBackend
	backends    *repository.Backend
	credentials *repository.Credential
	summaries   upstream.Summaries
}

// New 创建 AIBackend Service。
func New(
	aiBackends *repository.AIBackend,
	backends *repository.Backend,
	credentials *repository.Credential,
) *Service {
	return &Service{
		CRUD:        resource.NewCRUD[gatewayv1alpha1.AIBackendSpec, repository.ResourceListParams](aiBackends, "aibackend"),
		aiBackends:  aiBackends,
		backends:    backends,
		credentials: credentials,
		summaries:   upstream.NewSummaries(backends, credentials),
	}
}

// Get 读取指定 AIBackend，按需聚合关联网络后端与上游凭据摘要。
func (s *Service) Get(
	ctx context.Context,
	namespace, name string,
	includeSummary bool,
) (repository.AIBackendInfo, error) {
	backend, err := s.CRUD.Get(ctx, namespace, name)
	if err != nil {
		return repository.AIBackendInfo{}, err
	}

	result := repository.AIBackendInfo{Resource: backend}
	if includeSummary {
		item := upstreamItem(backend)
		if err := s.summaries.Get(ctx, namespace, &item, s.aiBackends.GetObservation); err != nil {
			return repository.AIBackendInfo{}, err
		}

		result.Backend = item.Backend
		result.CredentialSummary = item.CredentialSummary
	}

	return result, nil
}

// List 分页列出 AIBackend，按需批量聚合关联网络后端与上游凭据摘要。
func (s *Service) List(
	ctx context.Context,
	params ListParams,
) (repository.Page[repository.AIBackendInfo], error) {
	page, err := s.CRUD.List(ctx, params.ListParams)
	if err != nil {
		return repository.Page[repository.AIBackendInfo]{}, err
	}

	items := make([]repository.AIBackendInfo, len(page.Items))
	for i, item := range page.Items {
		items[i].Resource = item
	}

	if params.IncludeSummary && len(items) > 0 {
		upstreamItems := make([]*repository.UpstreamBackend, len(items))
		for i := range items {
			item := upstreamItem(items[i].Resource)
			upstreamItems[i] = &item
		}

		if err := s.summaries.Batch(ctx, params.Namespace, upstreamItems, s.aiBackends.ListObservations); err != nil {
			return repository.Page[repository.AIBackendInfo]{}, err
		}

		for i, item := range upstreamItems {
			items[i].Backend = item.Backend
			items[i].CredentialSummary = item.CredentialSummary
		}
	}

	return repository.Page[repository.AIBackendInfo]{Items: items, TotalCount: page.TotalCount, NextPageToken: page.NextPageToken}, nil
}

// DiscoverModels 使用模型服务绑定的网络后端和上游凭据，实时请求一次上游 GET <prefix>/models。
// 探测结果仅返回给调用方用于界面选型，不持久化；凭据原文仅用于本次出站请求头，绝不返回或记录。
func (s *Service) DiscoverModels(
	ctx context.Context,
	namespace, name string,
) ([]DiscoveredModel, error) {
	aiBackend, err := s.aiBackends.GetFromAPI(ctx, namespace, name)
	if err != nil {
		return nil, resource.Translate(err)
	}

	if !aiBackend.DeletionTimestamp.IsZero() {
		return nil, fmt.Errorf("%w: model backend is being deleted", ErrDiscoveryUnavailable)
	}

	backend, err := s.backends.GetFromAPI(ctx, namespace, aiBackend.Spec.BackendRef.Name)
	if err != nil {
		if errors.Is(err, repository.ErrNotFound) {
			return nil, fmt.Errorf("%w: network backend not found", ErrDiscoveryUnavailable)
		}

		return nil, err
	}

	if !backend.DeletionTimestamp.IsZero() || len(backend.Spec.Endpoints) == 0 {
		return nil, fmt.Errorf("%w: network backend is being deleted or has no endpoints", ErrDiscoveryUnavailable)
	}

	auth, err := upstream.ResolveAuthentication(ctx, s.credentials, namespace, aiBackend.Spec.SecurityPolicy)
	if errors.Is(err, upstream.ErrCredentialUnavailable) {
		return nil, fmt.Errorf("%w: %w", ErrDiscoveryAuthFailed, err)
	}

	if err != nil {
		return nil, err
	}

	models, err := repository.DiscoverModels(ctx, aiBackend.Spec.Schema, backend.Spec, auth.Header, auth.Value)
	switch {
	case errors.Is(err, repository.ErrDiscoveryUnauthorized):
		return nil, fmt.Errorf("%w: %w", ErrDiscoveryAuthFailed, err)
	case errors.Is(err, repository.ErrDiscoveryFailed):
		return nil, fmt.Errorf("%w: %w", ErrDiscoveryFailed, err)
	case err != nil:
		return nil, err
	}

	return models, nil
}

func upstreamItem(item repository.Resource[gatewayv1alpha1.AIBackendSpec]) repository.UpstreamBackend {
	return repository.UpstreamBackend{
		Name:           item.Name,
		BackendRef:     item.Spec.BackendRef,
		SecurityPolicy: item.Spec.SecurityPolicy,
	}
}
