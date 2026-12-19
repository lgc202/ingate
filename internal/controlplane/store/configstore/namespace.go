package configstore

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/lgc202/ingate/internal/controlplane/resource"
	"github.com/lgc202/ingate/internal/pkg/db/postgres"
	"github.com/lgc202/ingate/internal/pkg/gateway"
)

// CreateNamespace 创建命名空间并在事务提交时触发变更唤醒。
func (s *Store) CreateNamespace(ctx context.Context, ns resource.Namespace) (resource.Namespace, error) {
	ns.Cluster = gateway.NormalizeCluster(ns.Cluster)

	var out resource.Namespace
	err := s.inTxNotify(ctx, func(tx pgx.Tx) (int64, error) {
		row := tx.QueryRow(ctx, `
			INSERT INTO namespaces (cluster, name)
			VALUES ($1, $2)
			RETURNING cluster, name, version, spec_revision, created_at, updated_at
		`, ns.Cluster, ns.Name)

		if err := row.Scan(
			&out.Cluster,
			&out.Name,
			&out.Version,
			&out.Revision,
			&out.CreatedAt,
			&out.UpdatedAt,
		); err != nil {
			return 0, mapPGError(err, "create namespace")
		}

		return out.Revision, nil
	})
	if err != nil {
		return resource.Namespace{}, err
	}

	return out, nil
}

// ListNamespaces 按关键词分页列出指定集群的命名空间。
func (s *Store) ListNamespaces(ctx context.Context, params ListParams) ([]resource.Namespace, int64, error) {
	cluster, search, page, pageSize := normalizeListParams(params)
	limit, offset := postgres.PageBounds(page, pageSize)
	like := postgres.LikePattern(search)

	var total int64
	if err := s.pool.QueryRow(ctx, `
		SELECT count(*)
		FROM namespaces
		WHERE cluster = $1 AND ($2::text IS NULL OR name ILIKE $2 ESCAPE '!')
	`, cluster, like).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("count namespaces: %w", err)
	}

	rows, err := s.pool.Query(ctx, `
		SELECT cluster, name, version, spec_revision, created_at, updated_at
		FROM namespaces
		WHERE cluster = $1 AND ($2::text IS NULL OR name ILIKE $2 ESCAPE '!')
		ORDER BY name ASC
		LIMIT $3 OFFSET $4
	`, cluster, like, limit, offset)
	if err != nil {
		return nil, 0, fmt.Errorf("list namespaces: %w", err)
	}

	defer rows.Close()

	var items []resource.Namespace
	for rows.Next() {
		var ns resource.Namespace
		if err := rows.Scan(
			&ns.Cluster,
			&ns.Name,
			&ns.Version,
			&ns.Revision,
			&ns.CreatedAt,
			&ns.UpdatedAt,
		); err != nil {
			return nil, 0, fmt.Errorf("scan namespace: %w", err)
		}

		items = append(items, ns)
	}

	return items, total, rows.Err()
}

// DeleteNamespace 删除指定命名空间。
func (s *Store) DeleteNamespace(ctx context.Context, cluster, name string) error {
	cluster = gateway.NormalizeCluster(cluster)

	return s.inTxNotify(ctx, func(tx pgx.Tx) (int64, error) {
		tag, err := tx.Exec(ctx, `DELETE FROM namespaces WHERE cluster = $1 AND name = $2`, cluster, name)
		if err != nil {
			return 0, fmt.Errorf("delete namespace: %w", err)
		}

		if tag.RowsAffected() == 0 {
			return 0, ErrNotFound
		}

		return nextRevisionTx(ctx, tx)
	})
}

func listAllNamespacesTx(ctx context.Context, tx pgx.Tx, cluster string) ([]resource.Namespace, error) {
	rows, err := tx.Query(ctx, `
		SELECT cluster, name, version, spec_revision, created_at, updated_at
		FROM namespaces WHERE cluster = $1 ORDER BY name ASC
	`, cluster)
	if err != nil {
		return nil, fmt.Errorf("load snapshot namespaces: %w", err)
	}

	defer rows.Close()

	var items []resource.Namespace
	for rows.Next() {
		var ns resource.Namespace
		if err := rows.Scan(
			&ns.Cluster, &ns.Name, &ns.Version, &ns.Revision, &ns.CreatedAt, &ns.UpdatedAt,
		); err != nil {
			return nil, fmt.Errorf("scan snapshot namespace: %w", err)
		}

		items = append(items, ns)
	}

	return items, rows.Err()
}
