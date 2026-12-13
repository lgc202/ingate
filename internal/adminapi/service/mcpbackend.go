package service

import (
	"context"
	"errors"
	"fmt"

	"k8s.io/utils/ptr"

	"github.com/lgc202/ingate/internal/adminapi/discovery"
	"github.com/lgc202/ingate/internal/adminapi/errno"
	"github.com/lgc202/ingate/internal/adminapi/store"
	"github.com/lgc202/ingate/internal/adminapi/types"
	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
)

// ErrDiscoveryCredentialUnavailable 表示 MCP 服务的上游凭据不可用。
var ErrDiscoveryCredentialUnavailable = errors.New("MCPBackend upstream credential unavailable")

// MCPBackend 实现 MCP 服务管理用例、上游摘要聚合与工具目录探测。
type MCPBackend struct {
	*CRUD[gatewayv1alpha1.MCPBackendSpec, types.ListParams]
	mcpBackends *store.MCPBackend
	backends    *store.Backend
	credentials *store.Credential
}

// NewMCPBackend 创建 MCP 服务业务对象。
func NewMCPBackend(mcpBackends *store.MCPBackend, backends *store.Backend, credentials *store.Credential) *MCPBackend {
	return &MCPBackend{
		CRUD:        NewCRUD[gatewayv1alpha1.MCPBackendSpec](mcpBackends, "mcpbackend"),
		mcpBackends: mcpBackends,
		backends:    backends,
		credentials: credentials,
	}
}

// Get 读取指定 MCPBackend，按需聚合关联网络后端与上游凭据摘要。
func (s *MCPBackend) Get(
	ctx context.Context,
	namespace, name string,
	includeSummary bool,
) (UpstreamInfo[gatewayv1alpha1.MCPBackendSpec], error) {
	item, err := s.CRUD.Get(ctx, namespace, name)
	if err != nil {
		return UpstreamInfo[gatewayv1alpha1.MCPBackendSpec]{}, err
	}

	result := UpstreamInfo[gatewayv1alpha1.MCPBackendSpec]{Resource: item}
	if !includeSummary {
		return result, nil
	}

	backend, err := loadSingleBackend(ctx, s.backends, namespace, item.Spec.BackendRef.Name)
	if err != nil {
		return UpstreamInfo[gatewayv1alpha1.MCPBackendSpec]{}, err
	}

	result.Backend = backend
	if item.Spec.SecurityPolicy == nil {
		return result, nil
	}

	observation, err := s.mcpBackends.GetObservation(ctx, namespace, item.Name)
	if err != nil && !errors.Is(err, errno.ErrNotFound) {
		return UpstreamInfo[gatewayv1alpha1.MCPBackendSpec]{}, err
	}

	credential, err := loadSingleCredential(ctx, s.credentials, namespace, item.Spec.SecurityPolicy)
	if err != nil {
		return UpstreamInfo[gatewayv1alpha1.MCPBackendSpec]{}, err
	}

	result.CredentialSummary = credentialSummary(item.Spec.SecurityPolicy, observation, credential)

	return result, nil
}

// List 分页列出 MCPBackend，按需批量聚合关联网络后端与上游凭据摘要。
func (s *MCPBackend) List(
	ctx context.Context,
	params UpstreamListParams,
) (types.Page[UpstreamInfo[gatewayv1alpha1.MCPBackendSpec]], error) {
	page, err := s.CRUD.List(ctx, params.ListParams)
	if err != nil {
		return types.Page[UpstreamInfo[gatewayv1alpha1.MCPBackendSpec]]{}, err
	}

	items := make([]UpstreamInfo[gatewayv1alpha1.MCPBackendSpec], len(page.Items))
	for i, item := range page.Items {
		items[i].Resource = item
	}

	if params.IncludeSummary && len(items) > 0 {
		if err := s.enrichBatch(ctx, params.Namespace, items); err != nil {
			return types.Page[UpstreamInfo[gatewayv1alpha1.MCPBackendSpec]]{}, err
		}
	}

	return types.Page[UpstreamInfo[gatewayv1alpha1.MCPBackendSpec]]{
		Items:         items,
		TotalCount:    page.TotalCount,
		NextPageToken: page.NextPageToken,
	}, nil
}

// DiscoverTools 使用 API Server 当前的 MCP 服务配置及凭据探测工具目录。
func (s *MCPBackend) DiscoverTools(ctx context.Context, namespace, name string) ([]string, error) {
	item, err := s.mcpBackends.GetFromAPI(ctx, namespace, name)
	if err != nil {
		return nil, err
	}

	if !item.DeletionTimestamp.IsZero() {
		return nil, ErrDiscoveryUnavailable
	}

	backend, err := loadDiscoverableBackend(ctx, s.backends, namespace, item.Spec.BackendRef.Name)
	if err != nil {
		return nil, err
	}

	auth, err := resolveUpstreamAuth(ctx, s.credentials, namespace, item.Spec.SecurityPolicy)
	if errors.Is(err, errCredentialUnavailable) {
		return nil, fmt.Errorf("%w: %w", ErrDiscoveryCredentialUnavailable, err)
	}

	if err != nil {
		return nil, err
	}

	path := ptr.Deref(item.Spec.Path, "/mcp")
	names, err := discovery.DiscoverMCPTools(ctx, backend.Spec, path, auth.header, auth.value)
	if err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return nil, err
		}

		return nil, fmt.Errorf("%w: %w", ErrDiscoveryFailed, err)
	}

	return names, nil
}

func (s *MCPBackend) enrichBatch(
	ctx context.Context,
	namespace string,
	items []UpstreamInfo[gatewayv1alpha1.MCPBackendSpec],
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
		observations, err = s.mcpBackends.ListObservations(ctx, namespace)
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
