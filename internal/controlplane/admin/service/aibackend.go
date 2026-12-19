package service

import (
	"context"
	"errors"
	"fmt"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/lgc202/ingate/internal/controlplane/resource"
	"github.com/lgc202/ingate/internal/controlplane/store/configstore"
	"github.com/lgc202/ingate/internal/pkg/gateway"
	controlv1 "github.com/lgc202/ingate/internal/pkg/rpc/gen/control/v1"
)

// AIBackend 实现自包含模型服务管理用例、单事务内联凭据创建及经由数据面 edge 节点的私网模型探测。
type AIBackend struct {
	*CRUD[resource.AIBackend]
	config    *configstore.Store
	cluster   string
	readOnly  bool
	discovery DiscoveryClient
}

// NewAIBackend 创建模型服务业务对象。
func NewAIBackend(
	store ResourceStore[resource.AIBackend],
	config *configstore.Store,
	cluster string,
	readOnly bool,
	discovery DiscoveryClient,
) *AIBackend {
	return &AIBackend{
		CRUD:      NewCRUD(store, ResourceAIBackend),
		config:    config,
		cluster:   gateway.NormalizeCluster(cluster),
		readOnly:  readOnly,
		discovery: discovery,
	}
}

// CreateWithInlineAuth 在单事务内原子创建受管 API Key 凭据与 AIBackend（inlineAPIKey 为空时退化为普通创建）。
func (s *AIBackend) CreateWithInlineAuth(
	ctx context.Context,
	namespace, explicitName string,
	backend resource.AIBackend,
	inlineAPIKey string,
) (resource.AIBackend, error) {
	if inlineAPIKey == "" {
		return s.Create(ctx, namespace, explicitName, backend)
	}

	if s.readOnly {
		return resource.AIBackend{}, mapStoreError(errReadOnly, ResourceAIBackend)
	}

	name, err := resolveResourceName(explicitName, ResourceAIBackend)
	if err != nil {
		return resource.AIBackend{}, mapStoreError(err, ResourceAIBackend)
	}

	credDisplayName := backend.DisplayName
	if credDisplayName == "" {
		credDisplayName = name
	}

	cred, err := buildInlineAPIKeyCredential(s.cluster, namespace, credDisplayName+" API Key", inlineAPIKey)
	if err != nil {
		return resource.AIBackend{}, mapStoreError(err, ResourceAIBackend)
	}

	if backend.Auth == nil {
		backend.Auth = &resource.UpstreamAuth{Type: resource.UpstreamAuthTypeAPIKey}
	}

	backend.Auth.Type = resource.UpstreamAuthTypeAPIKey
	backend.Auth.Credential = cred.Meta.Name
	backend.Meta = resource.ResourceMeta{Cluster: s.cluster, Namespace: namespace, Name: name}
	resource.SetDefaultsAIBackend(&backend)
	if err := resource.ValidateAIBackend(&backend); err != nil {
		return resource.AIBackend{}, mapStoreError(fmt.Errorf("%w: %w", errInvalidSpec, err), ResourceAIBackend)
	}

	created, err := s.config.CreateAIBackendWithCredential(ctx, backend, cred)
	if err != nil {
		return resource.AIBackend{}, mapStoreError(err, ResourceAIBackend)
	}

	return created, nil
}

// DiscoverModels 通过数据面边缘节点代探测上游模型列表（凭据仅随单次请求透传，不落盘）。
func (s *AIBackend) DiscoverModels(ctx context.Context, namespace, name string) ([]DiscoveredModel, error) {
	if s.discovery == nil {
		return nil, ErrAIBackendDiscoveryUnavailable.WithCause(errors.New("dataplane discovery endpoint is not configured"))
	}

	aiBackend, err := s.config.GetAIBackend(ctx, s.cluster, namespace, name)
	if err != nil {
		return nil, mapStoreError(err, ResourceAIBackend)
	}

	resource.SetDefaultsAIBackend(&aiBackend)

	target, err := buildDiscoveryTarget(
		ctx, s.config, s.cluster, namespace,
		aiBackend.UpstreamNetwork, aiBackend.BasePath, aiBackend.Auth,
	)
	if err != nil {
		switch {
		case errors.Is(err, errBackendUnavailable):
			return nil, ErrAIBackendDiscoveryUnavailable.WithCause(err)
		case errors.Is(err, errCredentialUnavailable):
			return nil, ErrAIBackendDiscoveryAuthFailed.WithCause(err)
		default:
			return nil, mapStoreError(err, ResourceAIBackend)
		}
	}

	resp, err := s.discovery.DiscoverModels(ctx, &controlv1.DiscoverModelsRequest{
		Schema: string(aiBackend.Provider),
		Target: target,
	})
	if err != nil {
		if status.Code(err) == codes.Unauthenticated || status.Code(err) == codes.PermissionDenied {
			return nil, ErrAIBackendDiscoveryAuthFailed.WithCause(err)
		}

		return nil, ErrAIBackendDiscoveryFailed.WithCause(err)
	}

	models := make([]DiscoveredModel, len(resp.GetModels()))
	for i, id := range resp.GetModels() {
		models[i] = DiscoveredModel{ID: id}
	}

	return models, nil
}
