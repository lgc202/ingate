package service

import (
	"context"
	"fmt"

	"github.com/lgc202/ingate/internal/controlplane/resource"
	"github.com/lgc202/ingate/internal/controlplane/store/configstore"
	"github.com/lgc202/ingate/internal/pkg/gateway"
)

// Namespace 管理声明式配置真源中的逻辑命名空间。
type Namespace struct {
	config   *configstore.Store
	cluster  string
	readOnly bool
}

// NewNamespace 创建 Namespace 服务。
func NewNamespace(config *configstore.Store, cluster string, readOnly bool) *Namespace {
	return &Namespace{
		config:   config,
		cluster:  gateway.NormalizeCluster(cluster),
		readOnly: readOnly,
	}
}

// Create 创建指定名称的命名空间。
func (s *Namespace) Create(ctx context.Context, name string) (resource.Namespace, error) {
	if s.readOnly {
		return resource.Namespace{}, mapStoreError(errReadOnly, ResourceNamespace)
	}

	if err := resource.ValidateDNS1123Label(name); err != nil {
		return resource.Namespace{}, mapStoreError(fmt.Errorf("%w: %w", errInvalidSpec, err), ResourceNamespace)
	}

	created, err := s.config.CreateNamespace(ctx, resource.Namespace{
		Cluster: s.cluster,
		Name:    name,
	})
	if err != nil {
		return resource.Namespace{}, mapStoreError(err, ResourceNamespace)
	}

	return created, nil
}

// List 按关键词分页列出当前集群的命名空间。
func (s *Namespace) List(ctx context.Context, params ListParams) (Page[resource.Namespace], error) {
	params = params.WithDefaultPagination()
	rows, total, err := s.config.ListNamespaces(ctx, configstore.ListParams{
		Cluster:  s.cluster,
		Query:    params.Query,
		Page:     params.Page,
		PageSize: params.PageSize,
	})
	if err != nil {
		return Page[resource.Namespace]{}, mapStoreError(err, ResourceNamespace)
	}

	return Page[resource.Namespace]{
		Items:    rows,
		Total:    total,
		Page:     params.Page,
		PageSize: params.PageSize,
	}, nil
}
