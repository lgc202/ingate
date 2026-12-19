package configstore

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/lgc202/ingate/internal/controlplane/resource"
	"github.com/lgc202/ingate/internal/pkg/gateway"
)

// CreateBackend 创建普通 HTTP Backend。
func (s *Store) CreateBackend(ctx context.Context, b resource.Backend) (resource.Backend, error) {
	meta, err := createSpecRow(ctx, s, tableBackends, b.Meta, b.DisplayName, b)
	if err != nil {
		return resource.Backend{}, err
	}

	b.Meta = meta

	return b, nil
}

// GetBackend 读取单个 Backend。
func (s *Store) GetBackend(ctx context.Context, cluster, namespace, name string) (resource.Backend, error) {
	meta, item, err := getSpecRow[resource.Backend](ctx, s, tableBackends, cluster, namespace, name)
	if err != nil {
		return resource.Backend{}, err
	}

	item.Meta = meta

	return item, nil
}

// ListBackends 分页列出命名空间下的 Backend。
func (s *Store) ListBackends(ctx context.Context, namespace string, params ListParams) ([]resource.Backend, int64, error) {
	rows, total, err := listSpecRows[resource.Backend](ctx, s, tableBackends, namespace, params, nil, nil, "")
	if err != nil {
		return nil, 0, err
	}

	items := make([]resource.Backend, len(rows))
	for i, r := range rows {
		r.body.Meta = r.meta
		items[i] = r.body
	}

	return items, total, nil
}

// UpdateBackend 按乐观锁版本更新 Backend。
func (s *Store) UpdateBackend(ctx context.Context, b resource.Backend) (resource.Backend, error) {
	meta, err := updateSpecRow(ctx, s, tableBackends, b.Meta, b.DisplayName, b)
	if err != nil {
		return resource.Backend{}, err
	}

	b.Meta = meta

	return b, nil
}

// DeleteBackend 删除 Backend。
func (s *Store) DeleteBackend(ctx context.Context, cluster, namespace, name string) error {
	return deleteSpecRow(ctx, s, tableBackends, cluster, namespace, name)
}

// CreateAIBackend 创建自包含 AIBackend。
func (s *Store) CreateAIBackend(ctx context.Context, b resource.AIBackend) (resource.AIBackend, error) {
	meta, err := createSpecRow(ctx, s, tableAIBackends, b.Meta, b.DisplayName, b)
	if err != nil {
		return resource.AIBackend{}, err
	}

	b.Meta = meta

	return b, nil
}

// CreateAIBackendWithCredential 在单事务内原子创建受管 API Key 凭据与 AIBackend。
func (s *Store) CreateAIBackendWithCredential(ctx context.Context, b resource.AIBackend, cred resource.Credential) (resource.AIBackend, error) {
	b.Meta.Cluster = gateway.NormalizeCluster(b.Meta.Cluster)
	cred.Meta.Cluster = b.Meta.Cluster

	rawSpec, err := json.Marshal(b)
	if err != nil {
		return resource.AIBackend{}, fmt.Errorf("marshal ai_backends spec: %w", err)
	}

	var outMeta resource.ResourceMeta
	err = s.inTxNotify(ctx, func(tx pgx.Tx) (int64, error) {
		if _, err := s.insertCredentialTx(ctx, tx, cred); err != nil {
			return 0, err
		}

		if err := tx.QueryRow(ctx, `
			INSERT INTO ai_backends (cluster, namespace, name, display_name, spec)
			VALUES ($1, $2, $3, $4, $5)
			RETURNING cluster, namespace, name, version, spec_revision, created_at, updated_at
		`, b.Meta.Cluster, b.Meta.Namespace, b.Meta.Name, b.DisplayName, rawSpec).Scan(
			&outMeta.Cluster,
			&outMeta.Namespace,
			&outMeta.Name,
			&outMeta.Version,
			&outMeta.Revision,
			&outMeta.CreatedAt,
			&outMeta.UpdatedAt,
		); err != nil {
			return 0, mapPGError(err, "create ai_backends")
		}

		return outMeta.Revision, nil
	})
	if err != nil {
		return resource.AIBackend{}, err
	}

	b.Meta = outMeta

	return b, nil
}

// GetAIBackend 读取单个 AIBackend。
func (s *Store) GetAIBackend(ctx context.Context, cluster, namespace, name string) (resource.AIBackend, error) {
	meta, item, err := getSpecRow[resource.AIBackend](ctx, s, tableAIBackends, cluster, namespace, name)
	if err != nil {
		return resource.AIBackend{}, err
	}

	item.Meta = meta

	return item, nil
}

// ListAIBackends 分页列出命名空间下的 AIBackend。
func (s *Store) ListAIBackends(ctx context.Context, namespace string, params ListParams) ([]resource.AIBackend, int64, error) {
	rows, total, err := listSpecRows[resource.AIBackend](ctx, s, tableAIBackends, namespace, params, nil, nil, "")
	if err != nil {
		return nil, 0, err
	}

	items := make([]resource.AIBackend, len(rows))
	for i, r := range rows {
		r.body.Meta = r.meta
		items[i] = r.body
	}

	return items, total, nil
}

// UpdateAIBackend 按乐观锁版本更新 AIBackend。
func (s *Store) UpdateAIBackend(ctx context.Context, b resource.AIBackend) (resource.AIBackend, error) {
	meta, err := updateSpecRow(ctx, s, tableAIBackends, b.Meta, b.DisplayName, b)
	if err != nil {
		return resource.AIBackend{}, err
	}

	b.Meta = meta

	return b, nil
}

// DeleteAIBackend 删除 AIBackend。
func (s *Store) DeleteAIBackend(ctx context.Context, cluster, namespace, name string) error {
	return deleteSpecRow(ctx, s, tableAIBackends, cluster, namespace, name)
}

// CreateMCPBackend 创建自包含 MCPBackend。
func (s *Store) CreateMCPBackend(ctx context.Context, b resource.MCPBackend) (resource.MCPBackend, error) {
	meta, err := createSpecRow(ctx, s, tableMCPBackends, b.Meta, b.DisplayName, b)
	if err != nil {
		return resource.MCPBackend{}, err
	}

	b.Meta = meta

	return b, nil
}

// CreateMCPBackendWithCredential 在单事务内原子创建受管 API Key 凭据与 MCPBackend。
func (s *Store) CreateMCPBackendWithCredential(ctx context.Context, b resource.MCPBackend, cred resource.Credential) (resource.MCPBackend, error) {
	b.Meta.Cluster = gateway.NormalizeCluster(b.Meta.Cluster)
	cred.Meta.Cluster = b.Meta.Cluster

	rawSpec, err := json.Marshal(b)
	if err != nil {
		return resource.MCPBackend{}, fmt.Errorf("marshal mcp_backends spec: %w", err)
	}

	var outMeta resource.ResourceMeta
	err = s.inTxNotify(ctx, func(tx pgx.Tx) (int64, error) {
		if _, err := s.insertCredentialTx(ctx, tx, cred); err != nil {
			return 0, err
		}

		if err := tx.QueryRow(ctx, `
			INSERT INTO mcp_backends (cluster, namespace, name, display_name, spec)
			VALUES ($1, $2, $3, $4, $5)
			RETURNING cluster, namespace, name, version, spec_revision, created_at, updated_at
		`, b.Meta.Cluster, b.Meta.Namespace, b.Meta.Name, b.DisplayName, rawSpec).Scan(
			&outMeta.Cluster,
			&outMeta.Namespace,
			&outMeta.Name,
			&outMeta.Version,
			&outMeta.Revision,
			&outMeta.CreatedAt,
			&outMeta.UpdatedAt,
		); err != nil {
			return 0, mapPGError(err, "create mcp_backends")
		}

		return outMeta.Revision, nil
	})
	if err != nil {
		return resource.MCPBackend{}, err
	}

	b.Meta = outMeta

	return b, nil
}

// GetMCPBackend 读取单个 MCPBackend。
func (s *Store) GetMCPBackend(ctx context.Context, cluster, namespace, name string) (resource.MCPBackend, error) {
	meta, item, err := getSpecRow[resource.MCPBackend](ctx, s, tableMCPBackends, cluster, namespace, name)
	if err != nil {
		return resource.MCPBackend{}, err
	}

	item.Meta = meta

	return item, nil
}

// ListMCPBackends 分页列出命名空间下的 MCPBackend。
func (s *Store) ListMCPBackends(ctx context.Context, namespace string, params ListParams) ([]resource.MCPBackend, int64, error) {
	rows, total, err := listSpecRows[resource.MCPBackend](ctx, s, tableMCPBackends, namespace, params, nil, nil, "")
	if err != nil {
		return nil, 0, err
	}

	items := make([]resource.MCPBackend, len(rows))
	for i, r := range rows {
		r.body.Meta = r.meta
		items[i] = r.body
	}

	return items, total, nil
}

// UpdateMCPBackend 按乐观锁版本更新 MCPBackend。
func (s *Store) UpdateMCPBackend(ctx context.Context, b resource.MCPBackend) (resource.MCPBackend, error) {
	meta, err := updateSpecRow(ctx, s, tableMCPBackends, b.Meta, b.DisplayName, b)
	if err != nil {
		return resource.MCPBackend{}, err
	}

	b.Meta = meta

	return b, nil
}

// DeleteMCPBackend 删除 MCPBackend。
func (s *Store) DeleteMCPBackend(ctx context.Context, cluster, namespace, name string) error {
	return deleteSpecRow(ctx, s, tableMCPBackends, cluster, namespace, name)
}

func listAllBackendsTx(ctx context.Context, tx pgx.Tx, cluster string) ([]resource.Backend, error) {
	rows, err := listAllSpecTx[resource.Backend](ctx, tx, tableBackends, cluster)
	if err != nil {
		return nil, err
	}

	out := make([]resource.Backend, len(rows))
	for i, r := range rows {
		r.body.Meta = r.meta
		out[i] = r.body
	}

	return out, nil
}

func listAllAIBackendsTx(ctx context.Context, tx pgx.Tx, cluster string) ([]resource.AIBackend, error) {
	rows, err := listAllSpecTx[resource.AIBackend](ctx, tx, tableAIBackends, cluster)
	if err != nil {
		return nil, err
	}

	out := make([]resource.AIBackend, len(rows))
	for i, r := range rows {
		r.body.Meta = r.meta
		out[i] = r.body
	}

	return out, nil
}

func listAllMCPBackendsTx(ctx context.Context, tx pgx.Tx, cluster string) ([]resource.MCPBackend, error) {
	rows, err := listAllSpecTx[resource.MCPBackend](ctx, tx, tableMCPBackends, cluster)
	if err != nil {
		return nil, err
	}

	out := make([]resource.MCPBackend, len(rows))
	for i, r := range rows {
		r.body.Meta = r.meta
		out[i] = r.body
	}

	return out, nil
}
