package service

import (
	"context"
	"errors"
	"fmt"

	"github.com/lgc202/ingate/internal/controlplane/resource"
	"github.com/lgc202/ingate/internal/controlplane/store/configstore"
	"github.com/lgc202/ingate/internal/pkg/errorsx"
	"github.com/lgc202/ingate/internal/pkg/gateway"
	controlv1 "github.com/lgc202/ingate/internal/pkg/rpc/gen/control/v1"
)

// MCPBackend 实现自包含 MCP 服务管理用例、单事务内联凭据创建与经由数据面 edge 节点的私网工具探测。
type MCPBackend struct {
	*CRUD[resource.MCPBackend]
	config    *configstore.Store
	cluster   string
	readOnly  bool
	discovery DiscoveryClient
}

// NewMCPBackend 创建 MCP 服务业务对象。
func NewMCPBackend(
	store ResourceStore[resource.MCPBackend],
	config *configstore.Store,
	cluster string,
	readOnly bool,
	discovery DiscoveryClient,
) *MCPBackend {
	return &MCPBackend{
		CRUD:      NewCRUD(store, ResourceMCPBackend),
		config:    config,
		cluster:   gateway.NormalizeCluster(cluster),
		readOnly:  readOnly,
		discovery: discovery,
	}
}

// CreateWithInlineAuth 在单事务内原子创建受管 API Key 凭据与 MCPBackend（inlineAPIKey 为空时退化为普通创建）。
func (s *MCPBackend) CreateWithInlineAuth(
	ctx context.Context,
	namespace, explicitName string,
	backend resource.MCPBackend,
	inlineAPIKey string,
) (resource.MCPBackend, error) {
	if inlineAPIKey == "" {
		return s.Create(ctx, namespace, explicitName, backend)
	}

	if s.readOnly {
		return resource.MCPBackend{}, mapStoreError(errReadOnly, ResourceMCPBackend)
	}

	name, err := resolveResourceName(explicitName, ResourceMCPBackend)
	if err != nil {
		return resource.MCPBackend{}, mapStoreError(err, ResourceMCPBackend)
	}

	credDisplayName := backend.DisplayName
	if credDisplayName == "" {
		credDisplayName = name
	}

	cred, err := buildInlineAPIKeyCredential(s.cluster, namespace, credDisplayName+" API Key", inlineAPIKey)
	if err != nil {
		return resource.MCPBackend{}, mapStoreError(err, ResourceMCPBackend)
	}

	if backend.Auth == nil {
		backend.Auth = &resource.UpstreamAuth{Type: resource.UpstreamAuthTypeAPIKey}
	}

	backend.Auth.Type = resource.UpstreamAuthTypeAPIKey
	backend.Auth.Credential = cred.Meta.Name
	backend.Meta = resource.ResourceMeta{Cluster: s.cluster, Namespace: namespace, Name: name}
	resource.SetDefaultsMCPBackend(&backend)
	if err := resource.ValidateMCPBackend(&backend); err != nil {
		return resource.MCPBackend{}, mapStoreError(fmt.Errorf("%w: %w", errInvalidSpec, err), ResourceMCPBackend)
	}

	created, err := s.config.CreateMCPBackendWithCredential(ctx, backend, cred)
	if err != nil {
		return resource.MCPBackend{}, mapStoreError(err, ResourceMCPBackend)
	}

	return created, nil
}

// DiscoverTools 通过数据面边缘节点代探测上游 MCP 工具目录。
func (s *MCPBackend) DiscoverTools(ctx context.Context, namespace, name string) ([]string, error) {
	if s.discovery == nil {
		return nil, ErrMCPBackendDiscoveryUnavailable.WithCause(errors.New("dataplane discovery endpoint is not configured"))
	}

	item, err := s.config.GetMCPBackend(ctx, s.cluster, namespace, name)
	if err != nil {
		return nil, mapStoreError(err, ResourceMCPBackend)
	}

	resource.SetDefaultsMCPBackend(&item)

	target, err := buildDiscoveryTarget(
		ctx, s.config, s.cluster, namespace,
		item.UpstreamNetwork, item.Path, item.Auth,
	)
	if err != nil {
		switch {
		case errors.Is(err, errBackendUnavailable):
			return nil, ErrMCPBackendDiscoveryUnavailable.WithCause(err)
		case errors.Is(err, errCredentialUnavailable):
			return nil, ErrMCPBackendDiscoveryCredentialUnavailable.WithCause(err)
		default:
			return nil, mapStoreError(err, ResourceMCPBackend)
		}
	}

	resp, err := s.discovery.DiscoverTools(ctx, &controlv1.DiscoverToolsRequest{Target: target})
	if err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return nil, errorsx.FromError(err)
		}

		return nil, ErrMCPBackendDiscoveryFailed.WithCause(err)
	}

	names := make([]string, len(resp.GetTools()))
	for i, tool := range resp.GetTools() {
		names[i] = tool.GetName()
	}

	return names, nil
}
