// Package mcpbackend 实现 MCP 服务资源的管理用例。
package mcpbackend

import (
	"context"
	"errors"
	"fmt"

	"k8s.io/utils/ptr"

	"github.com/lgc202/ingate/internal/adminapi/repository"
	"github.com/lgc202/ingate/internal/adminapi/service/resource"
	"github.com/lgc202/ingate/internal/adminapi/service/upstream"
	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
)

var (
	// ErrDiscoveryUnavailable 表示 MCP 服务的网络配置不可用。
	ErrDiscoveryUnavailable = errors.New("MCPBackend tool discovery unavailable")
	// ErrDiscoveryCredentialUnavailable 表示 MCP 服务的上游凭据不可用。
	ErrDiscoveryCredentialUnavailable = errors.New("MCPBackend upstream credential unavailable")
	// ErrDiscoveryFailed 表示上游 MCP 工具目录探测失败。
	ErrDiscoveryFailed = errors.New("MCPBackend upstream tool discovery failed")
)

// Info 保存 MCPBackend 及其可选关联摘要。
type Info = repository.MCPBackendInfo

// ListParams 保存分页、展示名称包含匹配与聚合摘要开关。
type ListParams struct {
	resource.ListParams
	IncludeSummary bool
}

// Service 实现 MCPBackend 管理用例及可选的连接与凭据摘要聚合。
type Service struct {
	*resource.CRUD[gatewayv1alpha1.MCPBackendSpec, repository.ResourceListParams]
	mcpBackends *repository.MCPBackend
	backends    *repository.Backend
	credentials *repository.Credential
	summaries   upstream.Summaries
}

// New 创建 MCPBackend Service。
func New(
	mcpBackends *repository.MCPBackend,
	backends *repository.Backend,
	credentials *repository.Credential,
) *Service {
	return &Service{
		CRUD:        resource.NewCRUD[gatewayv1alpha1.MCPBackendSpec, repository.ResourceListParams](mcpBackends, "mcpbackend"),
		mcpBackends: mcpBackends,
		backends:    backends,
		credentials: credentials,
		summaries:   upstream.NewSummaries(backends, credentials),
	}
}

// Get 读取指定 MCPBackend，按需聚合关联网络后端与上游凭据摘要。
func (s *Service) Get(
	ctx context.Context,
	namespace, name string,
	includeSummary bool,
) (repository.MCPBackendInfo, error) {
	backend, err := s.CRUD.Get(ctx, namespace, name)
	if err != nil {
		return repository.MCPBackendInfo{}, err
	}

	result := repository.MCPBackendInfo{Resource: backend}
	if includeSummary {
		item := upstreamItem(backend)
		if err := s.summaries.Get(ctx, namespace, &item, s.mcpBackends.GetObservation); err != nil {
			return repository.MCPBackendInfo{}, err
		}

		result.Backend = item.Backend
		result.CredentialSummary = item.CredentialSummary
	}

	return result, nil
}

// List 分页列出 MCPBackend，按需批量聚合关联网络后端与上游凭据摘要。
func (s *Service) List(
	ctx context.Context,
	params ListParams,
) (repository.Page[repository.MCPBackendInfo], error) {
	page, err := s.CRUD.List(ctx, params.ListParams)
	if err != nil {
		return repository.Page[repository.MCPBackendInfo]{}, err
	}

	items := make([]repository.MCPBackendInfo, len(page.Items))
	for i, item := range page.Items {
		items[i].Resource = item
	}

	if params.IncludeSummary && len(items) > 0 {
		upstreamItems := make([]*repository.UpstreamBackend, len(items))
		for i := range items {
			item := upstreamItem(items[i].Resource)
			upstreamItems[i] = &item
		}

		if err := s.summaries.Batch(ctx, params.Namespace, upstreamItems, s.mcpBackends.ListObservations); err != nil {
			return repository.Page[repository.MCPBackendInfo]{}, err
		}

		for i, item := range upstreamItems {
			items[i].Backend = item.Backend
			items[i].CredentialSummary = item.CredentialSummary
		}
	}

	return repository.Page[repository.MCPBackendInfo]{Items: items, TotalCount: page.TotalCount, NextPageToken: page.NextPageToken}, nil
}

// DiscoverTools 使用 API Server 当前的 MCP 服务配置及凭据探测工具目录。
func (s *Service) DiscoverTools(ctx context.Context, namespace, name string) ([]string, error) {
	service, err := s.mcpBackends.GetFromAPI(ctx, namespace, name)
	if err != nil {
		return nil, resource.Translate(err)
	}

	if !service.DeletionTimestamp.IsZero() {
		return nil, ErrDiscoveryUnavailable
	}

	backend, err := s.backends.GetFromAPI(ctx, namespace, service.Spec.BackendRef.Name)
	if errors.Is(err, repository.ErrNotFound) {
		return nil, fmt.Errorf("%w: network backend not found", ErrDiscoveryUnavailable)
	}

	if err != nil {
		return nil, err
	}

	if !backend.DeletionTimestamp.IsZero() || len(backend.Spec.Endpoints) == 0 {
		return nil, fmt.Errorf("%w: network backend has no available endpoints", ErrDiscoveryUnavailable)
	}

	auth, err := upstream.ResolveAuthentication(ctx, s.credentials, namespace, service.Spec.SecurityPolicy)
	if errors.Is(err, upstream.ErrCredentialUnavailable) {
		return nil, fmt.Errorf("%w: %w", ErrDiscoveryCredentialUnavailable, err)
	}

	if err != nil {
		return nil, err
	}

	path := ptr.Deref(service.Spec.Path, "/mcp")
	names, err := repository.DiscoverMCPTools(ctx, backend, path, auth.Header, auth.Value)
	if err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return nil, err
		}

		return nil, fmt.Errorf("%w: %w", ErrDiscoveryFailed, err)
	}

	return names, nil
}

func upstreamItem(item repository.Resource[gatewayv1alpha1.MCPBackendSpec]) repository.UpstreamBackend {
	return repository.UpstreamBackend{
		Name:           item.Name,
		BackendRef:     item.Spec.BackendRef,
		SecurityPolicy: item.Spec.SecurityPolicy,
	}
}
