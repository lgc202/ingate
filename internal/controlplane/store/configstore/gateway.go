package configstore

import (
	"context"

	"github.com/jackc/pgx/v5"

	"github.com/lgc202/ingate/internal/controlplane/resource"
)

// CreateGateway 创建 Gateway。
func (s *Store) CreateGateway(ctx context.Context, gw resource.Gateway) (resource.Gateway, error) {
	meta, err := createSpecRow(ctx, s, tableGateways, gw.Meta, gw.DisplayName, gw)
	if err != nil {
		return resource.Gateway{}, err
	}

	gw.Meta = meta

	return gw, nil
}

// GetGateway 读取单个 Gateway。
func (s *Store) GetGateway(ctx context.Context, cluster, namespace, name string) (resource.Gateway, error) {
	meta, item, err := getSpecRow[resource.Gateway](ctx, s, tableGateways, cluster, namespace, name)
	if err != nil {
		return resource.Gateway{}, err
	}

	item.Meta = meta

	return item, nil
}

// ListGateways 分页列出命名空间下的 Gateway。
func (s *Store) ListGateways(ctx context.Context, namespace string, params ListParams) ([]resource.Gateway, int64, error) {
	rows, total, err := listSpecRows[resource.Gateway](ctx, s, tableGateways, namespace, params, nil, nil, "")
	if err != nil {
		return nil, 0, err
	}

	items := make([]resource.Gateway, len(rows))
	for i, r := range rows {
		r.body.Meta = r.meta
		items[i] = r.body
	}

	return items, total, nil
}

// UpdateGateway 按乐观锁版本更新 Gateway。
func (s *Store) UpdateGateway(ctx context.Context, gw resource.Gateway) (resource.Gateway, error) {
	meta, err := updateSpecRow(ctx, s, tableGateways, gw.Meta, gw.DisplayName, gw)
	if err != nil {
		return resource.Gateway{}, err
	}

	gw.Meta = meta

	return gw, nil
}

// DeleteGateway 删除 Gateway。
func (s *Store) DeleteGateway(ctx context.Context, cluster, namespace, name string) error {
	return deleteSpecRow(ctx, s, tableGateways, cluster, namespace, name)
}

func listAllGatewaysTx(ctx context.Context, tx pgx.Tx, cluster string) ([]resource.Gateway, error) {
	rows, err := listAllSpecTx[resource.Gateway](ctx, tx, tableGateways, cluster)
	if err != nil {
		return nil, err
	}

	out := make([]resource.Gateway, len(rows))
	for i, r := range rows {
		r.body.Meta = r.meta
		out[i] = r.body
	}

	return out, nil
}
