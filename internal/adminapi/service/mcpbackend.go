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
	summary     upstreamSummaryReader[gatewayv1alpha1.MCPBackendSpec]
	mcpBackends *store.MCPBackend
	backends    *store.Backend
	credentials *store.Credential
}

// NewMCPBackend 创建 MCP 服务业务对象。
func NewMCPBackend(mcpBackends *store.MCPBackend, backends *store.Backend, credentials *store.Credential) *MCPBackend {
	crud := NewCRUD[gatewayv1alpha1.MCPBackendSpec](mcpBackends, "mcpbackend", errno.MCPBackend)

	return &MCPBackend{
		CRUD: crud,
		summary: upstreamSummaryReader[gatewayv1alpha1.MCPBackendSpec]{
			crud:        crud,
			observer:    mcpBackends,
			backends:    backends,
			credentials: credentials,
			backendName: func(spec gatewayv1alpha1.MCPBackendSpec) string { return spec.BackendRef.Name },
			policyOf: func(spec gatewayv1alpha1.MCPBackendSpec) *gatewayv1alpha1.UpstreamSecurityPolicy {
				return spec.SecurityPolicy
			},
		},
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
	return s.summary.get(ctx, namespace, name, includeSummary)
}

// List 分页列出 MCPBackend，按需批量聚合关联网络后端与上游凭据摘要。
func (s *MCPBackend) List(
	ctx context.Context,
	params UpstreamListParams,
) (types.Page[UpstreamInfo[gatewayv1alpha1.MCPBackendSpec]], error) {
	return s.summary.list(ctx, params)
}

// DiscoverTools 使用 API Server 当前的 MCP 服务配置及凭据探测工具目录。
func (s *MCPBackend) DiscoverTools(ctx context.Context, namespace, name string) ([]string, error) {
	item, err := s.mcpBackends.GetFromAPI(ctx, namespace, name)
	if err != nil {
		return nil, errno.MCPBackend.From(err)
	}

	if !item.DeletionTimestamp.IsZero() {
		return nil, errno.MCPBackendDiscoveryUnavailable.WithCause(ErrDiscoveryUnavailable)
	}

	backend, err := loadDiscoverableBackend(ctx, s.backends, namespace, item.Spec.BackendRef.Name)
	if err != nil {
		return nil, mapMCPBackendDiscoveryError(err)
	}

	auth, err := resolveUpstreamAuth(ctx, s.credentials, namespace, item.Spec.SecurityPolicy)
	if errors.Is(err, errCredentialUnavailable) {
		return nil, errno.MCPBackendDiscoveryCredentialUnavailable.WithCause(fmt.Errorf("%w: %w", ErrDiscoveryCredentialUnavailable, err))
	}

	if err != nil {
		return nil, mapMCPBackendDiscoveryError(err)
	}

	path := ptr.Deref(item.Spec.Path, "/mcp")
	names, err := discovery.DiscoverMCPTools(ctx, backend.Spec, path, auth.header, auth.value)
	if err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return nil, errno.Fallback(err)
		}

		return nil, errno.MCPBackendDiscoveryFailed.WithCause(fmt.Errorf("%w: %w", ErrDiscoveryFailed, err))
	}

	return names, nil
}

func mapMCPBackendDiscoveryError(err error) error {
	switch {
	case errors.Is(err, ErrDiscoveryUnavailable):
		return errno.MCPBackendDiscoveryUnavailable.WithCause(err)
	case errors.Is(err, ErrDiscoveryCredentialUnavailable):
		return errno.MCPBackendDiscoveryCredentialUnavailable.WithCause(err)
	case errors.Is(err, ErrDiscoveryFailed):
		return errno.MCPBackendDiscoveryFailed.WithCause(err)
	default:
		return errno.MCPBackend.From(err)
	}
}
