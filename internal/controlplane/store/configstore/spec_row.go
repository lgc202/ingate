package configstore

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/lgc202/ingate/internal/controlplane/resource"
	"github.com/lgc202/ingate/internal/pkg/db/postgres"
	"github.com/lgc202/ingate/internal/pkg/gateway"
)

type resourceTable string

const (
	tableGateways       resourceTable = "gateways"
	tableBackends       resourceTable = "backends"
	tableAIBackends     resourceTable = "ai_backends"
	tableMCPBackends    resourceTable = "mcp_backends"
	tableHTTPRoutes     resourceTable = "http_routes"
	tableModelRoutes    resourceTable = "model_routes"
	tableMCPRoutes      resourceTable = "mcp_routes"
	tableConsumers      resourceTable = "consumers"
	tableConsumerKeys   resourceTable = "consumer_keys"
	tableAccountRules   resourceTable = "account_rules"
	tableModelPricings  resourceTable = "model_pricings"
	tableBudgetPolicies resourceTable = "budget_policies"
)

type specRow[T any] struct {
	meta resource.ResourceMeta
	body T
}

func createSpecRow[T any](
	ctx context.Context,
	s *Store,
	table resourceTable,
	meta resource.ResourceMeta,
	displayName string,
	body T,
) (resource.ResourceMeta, error) {
	meta.Cluster = gateway.NormalizeCluster(meta.Cluster)
	rawSpec, err := json.Marshal(body)
	if err != nil {
		return resource.ResourceMeta{}, fmt.Errorf("marshal %s spec: %w", table, err)
	}

	var out resource.ResourceMeta
	err = s.inTxNotify(ctx, func(tx pgx.Tx) (int64, error) {
		query := fmt.Sprintf(`
			INSERT INTO %s (cluster, namespace, name, display_name, spec)
			VALUES ($1, $2, $3, $4, $5)
			RETURNING cluster, namespace, name, version, spec_revision, created_at, updated_at
		`, table)

		if err := tx.QueryRow(ctx, query, meta.Cluster, meta.Namespace, meta.Name, displayName, rawSpec).Scan(
			&out.Cluster,
			&out.Namespace,
			&out.Name,
			&out.Version,
			&out.Revision,
			&out.CreatedAt,
			&out.UpdatedAt,
		); err != nil {
			return 0, mapPGError(err, "create "+string(table))
		}

		return out.Revision, nil
	})
	if err != nil {
		return resource.ResourceMeta{}, err
	}

	return out, nil
}

func getSpecRow[T any](
	ctx context.Context,
	s *Store,
	table resourceTable,
	cluster, namespace, name string,
) (resource.ResourceMeta, T, error) {
	var zero T
	cluster = gateway.NormalizeCluster(cluster)

	var meta resource.ResourceMeta
	var raw []byte
	query := fmt.Sprintf(`
		SELECT cluster, namespace, name, spec, version, spec_revision, created_at, updated_at
		FROM %s
		WHERE cluster = $1 AND namespace = $2 AND name = $3
	`, table)

	err := s.pool.QueryRow(ctx, query, cluster, namespace, name).Scan(
		&meta.Cluster,
		&meta.Namespace,
		&meta.Name,
		&raw,
		&meta.Version,
		&meta.Revision,
		&meta.CreatedAt,
		&meta.UpdatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return resource.ResourceMeta{}, zero, ErrNotFound
	}

	if err != nil {
		return resource.ResourceMeta{}, zero, fmt.Errorf("get %s: %w", table, err)
	}

	var body T
	if err := json.Unmarshal(raw, &body); err != nil {
		return resource.ResourceMeta{}, zero, fmt.Errorf("unmarshal %s spec: %w", table, err)
	}

	return meta, body, nil
}

func listSpecRows[T any](
	ctx context.Context,
	s *Store,
	table resourceTable,
	namespace string,
	params ListParams,
	gatewayFilter []byte,
	backendFilter []byte,
	backendField string,
) ([]specRow[T], int64, error) {
	cluster, search, page, pageSize := normalizeListParams(params)
	limit, offset := postgres.PageBounds(page, pageSize)
	like := postgres.LikePattern(search)

	whereParts := []string{
		"cluster = $1",
		"namespace = $2",
		"($3::text IS NULL OR name ILIKE $3 ESCAPE '!' OR display_name ILIKE $3 ESCAPE '!')",
	}
	args := []any{cluster, namespace, like}

	if len(gatewayFilter) > 0 {
		args = append(args, gatewayFilter)
		whereParts = append(whereParts, fmt.Sprintf("spec->'gatewayRefs' @> $%d::jsonb", len(args)))
	}

	if len(backendFilter) > 0 && backendField != "" {
		args = append(args, backendFilter)
		whereParts = append(whereParts, fmt.Sprintf("spec->'%s' @> $%d::jsonb", backendField, len(args)))
	}

	whereClause := strings.Join(whereParts, " AND ")

	countSQL := fmt.Sprintf(`SELECT count(*) FROM %s WHERE %s`, table, whereClause)
	var total int64
	if err := s.pool.QueryRow(ctx, countSQL, args...).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("count %s: %w", table, err)
	}

	limitIdx := len(args) + 1
	offsetIdx := len(args) + 2
	listSQL := fmt.Sprintf(`
		SELECT cluster, namespace, name, spec, version, spec_revision, created_at, updated_at
		FROM %s
		WHERE %s
		ORDER BY created_at DESC, name ASC
		LIMIT $%d OFFSET $%d
	`, table, whereClause, limitIdx, offsetIdx)

	listArgs := append(args, limit, offset)
	rows, err := s.pool.Query(ctx, listSQL, listArgs...)
	if err != nil {
		return nil, 0, fmt.Errorf("list %s: %w", table, err)
	}

	defer rows.Close()

	var items []specRow[T]
	for rows.Next() {
		var item specRow[T]
		var raw []byte
		if err := rows.Scan(
			&item.meta.Cluster,
			&item.meta.Namespace,
			&item.meta.Name,
			&raw,
			&item.meta.Version,
			&item.meta.Revision,
			&item.meta.CreatedAt,
			&item.meta.UpdatedAt,
		); err != nil {
			return nil, 0, fmt.Errorf("scan %s: %w", table, err)
		}

		if err := json.Unmarshal(raw, &item.body); err != nil {
			return nil, 0, fmt.Errorf("unmarshal %s spec: %w", table, err)
		}

		items = append(items, item)
	}

	return items, total, rows.Err()
}

func updateSpecRow[T any](
	ctx context.Context,
	s *Store,
	table resourceTable,
	meta resource.ResourceMeta,
	displayName string,
	body T,
) (resource.ResourceMeta, error) {
	meta.Cluster = gateway.NormalizeCluster(meta.Cluster)
	rawSpec, err := json.Marshal(body)
	if err != nil {
		return resource.ResourceMeta{}, fmt.Errorf("marshal %s spec: %w", table, err)
	}

	var out resource.ResourceMeta
	err = s.inTxNotify(ctx, func(tx pgx.Tx) (int64, error) {
		var query string
		var args []any
		if meta.Version > 0 {
			query = fmt.Sprintf(`
				UPDATE %s
				SET display_name = $4, spec = $5, version = version + 1,
				    spec_revision = nextval('ingate_spec_revision_seq'), updated_at = now()
				WHERE cluster = $1 AND namespace = $2 AND name = $3 AND version = $6
				RETURNING cluster, namespace, name, version, spec_revision, created_at, updated_at
			`, table)
			args = []any{meta.Cluster, meta.Namespace, meta.Name, displayName, rawSpec, meta.Version}
		} else {
			query = fmt.Sprintf(`
				UPDATE %s
				SET display_name = $4, spec = $5, version = version + 1,
				    spec_revision = nextval('ingate_spec_revision_seq'), updated_at = now()
				WHERE cluster = $1 AND namespace = $2 AND name = $3
				RETURNING cluster, namespace, name, version, spec_revision, created_at, updated_at
			`, table)
			args = []any{meta.Cluster, meta.Namespace, meta.Name, displayName, rawSpec}
		}

		err := tx.QueryRow(ctx, query, args...).Scan(
			&out.Cluster,
			&out.Namespace,
			&out.Name,
			&out.Version,
			&out.Revision,
			&out.CreatedAt,
			&out.UpdatedAt,
		)
		if errors.Is(err, pgx.ErrNoRows) {
			if meta.Version > 0 {
				var exists bool
				existsSQL := fmt.Sprintf(`SELECT EXISTS(SELECT 1 FROM %s WHERE cluster = $1 AND namespace = $2 AND name = $3)`, table)
				if checkErr := tx.QueryRow(ctx, existsSQL, meta.Cluster, meta.Namespace, meta.Name).Scan(&exists); checkErr == nil && exists {
					return 0, ErrConflict
				}
			}

			return 0, ErrNotFound
		}

		if err != nil {
			return 0, mapPGError(err, "update "+string(table))
		}

		return out.Revision, nil
	})
	if err != nil {
		return resource.ResourceMeta{}, err
	}

	return out, nil
}

func deleteSpecRow(ctx context.Context, s *Store, table resourceTable, cluster, namespace, name string) error {
	cluster = gateway.NormalizeCluster(cluster)

	return s.inTxNotify(ctx, func(tx pgx.Tx) (int64, error) {
		query := fmt.Sprintf(`DELETE FROM %s WHERE cluster = $1 AND namespace = $2 AND name = $3`, table)
		tag, err := tx.Exec(ctx, query, cluster, namespace, name)
		if err != nil {
			return 0, fmt.Errorf("delete %s: %w", table, err)
		}

		if tag.RowsAffected() == 0 {
			return 0, ErrNotFound
		}

		return nextRevisionTx(ctx, tx)
	})
}

func listAllSpecTx[T any](ctx context.Context, tx pgx.Tx, table resourceTable, cluster string) ([]specRow[T], error) {
	query := fmt.Sprintf(`
		SELECT cluster, namespace, name, spec, version, spec_revision, created_at, updated_at
		FROM %s WHERE cluster = $1 ORDER BY namespace ASC, name ASC
	`, table)

	rows, err := tx.Query(ctx, query, cluster)
	if err != nil {
		return nil, fmt.Errorf("load snapshot %s: %w", table, err)
	}

	defer rows.Close()

	var items []specRow[T]
	for rows.Next() {
		var item specRow[T]
		var raw []byte
		if err := rows.Scan(
			&item.meta.Cluster, &item.meta.Namespace, &item.meta.Name,
			&raw, &item.meta.Version, &item.meta.Revision, &item.meta.CreatedAt, &item.meta.UpdatedAt,
		); err != nil {
			return nil, fmt.Errorf("scan snapshot %s: %w", table, err)
		}

		if err := json.Unmarshal(raw, &item.body); err != nil {
			return nil, fmt.Errorf("unmarshal snapshot %s: %w", table, err)
		}

		items = append(items, item)
	}

	return items, rows.Err()
}
