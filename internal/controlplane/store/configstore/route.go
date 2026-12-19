package configstore

import (
	"context"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/lgc202/ingate/internal/controlplane/resource"
	"github.com/lgc202/ingate/internal/pkg/db/postgres"
)

// CreateHTTPRoute 创建 HTTPRoute。
func (s *Store) CreateHTTPRoute(ctx context.Context, r resource.HTTPRoute) (resource.HTTPRoute, error) {
	meta, err := createSpecRow(ctx, s, tableHTTPRoutes, r.Meta, r.DisplayName, r)
	if err != nil {
		return resource.HTTPRoute{}, err
	}

	r.Meta = meta

	return r, nil
}

// GetHTTPRoute 读取单个 HTTPRoute。
func (s *Store) GetHTTPRoute(ctx context.Context, cluster, namespace, name string) (resource.HTTPRoute, error) {
	meta, item, err := getSpecRow[resource.HTTPRoute](ctx, s, tableHTTPRoutes, cluster, namespace, name)
	if err != nil {
		return resource.HTTPRoute{}, err
	}

	item.Meta = meta

	return item, nil
}

// ListHTTPRoutes 按网关、后端与关键词分页列出命名空间下的 HTTPRoute。
func (s *Store) ListHTTPRoutes(ctx context.Context, namespace string, params ListParams) ([]resource.HTTPRoute, int64, error) {
	gwFilter, err := postgres.GatewayRefFilter(strings.TrimSpace(params.Gateway))
	if err != nil {
		return nil, 0, err
	}

	backendFilter, err := postgres.RuleTargetBackendFilter(strings.TrimSpace(params.Backend))
	if err != nil {
		return nil, 0, err
	}

	rows, total, err := listSpecRows[resource.HTTPRoute](ctx, s, tableHTTPRoutes, namespace, params, gwFilter, backendFilter, "rules")
	if err != nil {
		return nil, 0, err
	}

	items := make([]resource.HTTPRoute, len(rows))
	for i, r := range rows {
		r.body.Meta = r.meta
		items[i] = r.body
	}

	return items, total, nil
}

// UpdateHTTPRoute 按乐观锁版本更新 HTTPRoute。
func (s *Store) UpdateHTTPRoute(ctx context.Context, r resource.HTTPRoute) (resource.HTTPRoute, error) {
	meta, err := updateSpecRow(ctx, s, tableHTTPRoutes, r.Meta, r.DisplayName, r)
	if err != nil {
		return resource.HTTPRoute{}, err
	}

	r.Meta = meta

	return r, nil
}

// DeleteHTTPRoute 删除 HTTPRoute。
func (s *Store) DeleteHTTPRoute(ctx context.Context, cluster, namespace, name string) error {
	return deleteSpecRow(ctx, s, tableHTTPRoutes, cluster, namespace, name)
}

// CreateModelRoute 创建 ModelRoute。
func (s *Store) CreateModelRoute(ctx context.Context, r resource.ModelRoute) (resource.ModelRoute, error) {
	meta, err := createSpecRow(ctx, s, tableModelRoutes, r.Meta, r.DisplayName, r)
	if err != nil {
		return resource.ModelRoute{}, err
	}

	r.Meta = meta

	return r, nil
}

// GetModelRoute 读取单个 ModelRoute。
func (s *Store) GetModelRoute(ctx context.Context, cluster, namespace, name string) (resource.ModelRoute, error) {
	meta, item, err := getSpecRow[resource.ModelRoute](ctx, s, tableModelRoutes, cluster, namespace, name)
	if err != nil {
		return resource.ModelRoute{}, err
	}

	item.Meta = meta

	return item, nil
}

// ListModelRoutes 按网关、后端与关键词分页列出命名空间下的 ModelRoute。
func (s *Store) ListModelRoutes(ctx context.Context, namespace string, params ListParams) ([]resource.ModelRoute, int64, error) {
	gwFilter, err := postgres.GatewayRefFilter(strings.TrimSpace(params.Gateway))
	if err != nil {
		return nil, 0, err
	}

	backendFilter, err := postgres.RuleTargetBackendFilter(strings.TrimSpace(params.Backend))
	if err != nil {
		return nil, 0, err
	}

	rows, total, err := listSpecRows[resource.ModelRoute](ctx, s, tableModelRoutes, namespace, params, gwFilter, backendFilter, "rules")
	if err != nil {
		return nil, 0, err
	}

	items := make([]resource.ModelRoute, len(rows))
	for i, r := range rows {
		r.body.Meta = r.meta
		items[i] = r.body
	}

	return items, total, nil
}

// UpdateModelRoute 按乐观锁版本更新 ModelRoute。
func (s *Store) UpdateModelRoute(ctx context.Context, r resource.ModelRoute) (resource.ModelRoute, error) {
	meta, err := updateSpecRow(ctx, s, tableModelRoutes, r.Meta, r.DisplayName, r)
	if err != nil {
		return resource.ModelRoute{}, err
	}

	r.Meta = meta

	return r, nil
}

// DeleteModelRoute 删除 ModelRoute。
func (s *Store) DeleteModelRoute(ctx context.Context, cluster, namespace, name string) error {
	return deleteSpecRow(ctx, s, tableModelRoutes, cluster, namespace, name)
}

// CreateMCPRoute 创建 MCPRoute。
func (s *Store) CreateMCPRoute(ctx context.Context, r resource.MCPRoute) (resource.MCPRoute, error) {
	meta, err := createSpecRow(ctx, s, tableMCPRoutes, r.Meta, r.DisplayName, r)
	if err != nil {
		return resource.MCPRoute{}, err
	}

	r.Meta = meta

	return r, nil
}

// GetMCPRoute 读取单个 MCPRoute。
func (s *Store) GetMCPRoute(ctx context.Context, cluster, namespace, name string) (resource.MCPRoute, error) {
	meta, item, err := getSpecRow[resource.MCPRoute](ctx, s, tableMCPRoutes, cluster, namespace, name)
	if err != nil {
		return resource.MCPRoute{}, err
	}

	item.Meta = meta

	return item, nil
}

// ListMCPRoutes 按网关、后端与关键词分页列出命名空间下的 MCPRoute。
func (s *Store) ListMCPRoutes(ctx context.Context, namespace string, params ListParams) ([]resource.MCPRoute, int64, error) {
	gwFilter, err := postgres.GatewayRefFilter(strings.TrimSpace(params.Gateway))
	if err != nil {
		return nil, 0, err
	}

	backendFilter, err := postgres.TargetBackendFilter(strings.TrimSpace(params.Backend))
	if err != nil {
		return nil, 0, err
	}

	rows, total, err := listSpecRows[resource.MCPRoute](ctx, s, tableMCPRoutes, namespace, params, gwFilter, backendFilter, "targets")
	if err != nil {
		return nil, 0, err
	}

	items := make([]resource.MCPRoute, len(rows))
	for i, r := range rows {
		r.body.Meta = r.meta
		items[i] = r.body
	}

	return items, total, nil
}

// UpdateMCPRoute 按乐观锁版本更新 MCPRoute。
func (s *Store) UpdateMCPRoute(ctx context.Context, r resource.MCPRoute) (resource.MCPRoute, error) {
	meta, err := updateSpecRow(ctx, s, tableMCPRoutes, r.Meta, r.DisplayName, r)
	if err != nil {
		return resource.MCPRoute{}, err
	}

	r.Meta = meta

	return r, nil
}

// DeleteMCPRoute 删除 MCPRoute。
func (s *Store) DeleteMCPRoute(ctx context.Context, cluster, namespace, name string) error {
	return deleteSpecRow(ctx, s, tableMCPRoutes, cluster, namespace, name)
}

func listAllHTTPRoutesTx(ctx context.Context, tx pgx.Tx, cluster string) ([]resource.HTTPRoute, error) {
	rows, err := listAllSpecTx[resource.HTTPRoute](ctx, tx, tableHTTPRoutes, cluster)
	if err != nil {
		return nil, err
	}

	out := make([]resource.HTTPRoute, len(rows))
	for i, r := range rows {
		r.body.Meta = r.meta
		out[i] = r.body
	}

	return out, nil
}

func listAllModelRoutesTx(ctx context.Context, tx pgx.Tx, cluster string) ([]resource.ModelRoute, error) {
	rows, err := listAllSpecTx[resource.ModelRoute](ctx, tx, tableModelRoutes, cluster)
	if err != nil {
		return nil, err
	}

	out := make([]resource.ModelRoute, len(rows))
	for i, r := range rows {
		r.body.Meta = r.meta
		out[i] = r.body
	}

	return out, nil
}

func listAllMCPRoutesTx(ctx context.Context, tx pgx.Tx, cluster string) ([]resource.MCPRoute, error) {
	rows, err := listAllSpecTx[resource.MCPRoute](ctx, tx, tableMCPRoutes, cluster)
	if err != nil {
		return nil, err
	}

	out := make([]resource.MCPRoute, len(rows))
	for i, r := range rows {
		r.body.Meta = r.meta
		out[i] = r.body
	}

	return out, nil
}
