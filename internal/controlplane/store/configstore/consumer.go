package configstore

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/lgc202/ingate/internal/controlplane/resource"
	"github.com/lgc202/ingate/internal/pkg/db/postgres"
	"github.com/lgc202/ingate/internal/pkg/gateway"
)

// CreateConsumer 创建 Consumer（仅 Consumer 分配独立 UID 隔离同名重建配额桶）。
func (s *Store) CreateConsumer(ctx context.Context, c resource.Consumer) (resource.Consumer, error) {
	c.Meta.Cluster = gateway.NormalizeCluster(c.Meta.Cluster)
	if c.UID == "" {
		c.UID = uuid.NewString()
	}

	rawSpec, err := json.Marshal(c)
	if err != nil {
		return resource.Consumer{}, fmt.Errorf("marshal consumer spec: %w", err)
	}

	var outMeta resource.ResourceMeta
	var outUID string
	err = s.inTxNotify(ctx, func(tx pgx.Tx) (int64, error) {
		if err := tx.QueryRow(ctx, `
			INSERT INTO consumers (cluster, namespace, name, uid, display_name, spec)
			VALUES ($1, $2, $3, $4, $5, $6)
			RETURNING cluster, namespace, name, uid, version, spec_revision, created_at, updated_at
		`, c.Meta.Cluster, c.Meta.Namespace, c.Meta.Name, c.UID, c.DisplayName, rawSpec).Scan(
			&outMeta.Cluster,
			&outMeta.Namespace,
			&outMeta.Name,
			&outUID,
			&outMeta.Version,
			&outMeta.Revision,
			&outMeta.CreatedAt,
			&outMeta.UpdatedAt,
		); err != nil {
			return 0, mapPGError(err, "create consumers")
		}

		return outMeta.Revision, nil
	})
	if err != nil {
		return resource.Consumer{}, err
	}

	c.Meta = outMeta
	c.UID = outUID

	return c, nil
}

// GetConsumer 读取单个 Consumer。
func (s *Store) GetConsumer(ctx context.Context, cluster, namespace, name string) (resource.Consumer, error) {
	cluster = gateway.NormalizeCluster(cluster)

	var meta resource.ResourceMeta
	var uid string
	var raw []byte
	err := s.pool.QueryRow(ctx, `
		SELECT cluster, namespace, name, uid, spec, version, spec_revision, created_at, updated_at
		FROM consumers
		WHERE cluster = $1 AND namespace = $2 AND name = $3
	`, cluster, namespace, name).Scan(
		&meta.Cluster,
		&meta.Namespace,
		&meta.Name,
		&uid,
		&raw,
		&meta.Version,
		&meta.Revision,
		&meta.CreatedAt,
		&meta.UpdatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return resource.Consumer{}, ErrNotFound
	}

	if err != nil {
		return resource.Consumer{}, fmt.Errorf("get consumers: %w", err)
	}

	var item resource.Consumer
	if err := json.Unmarshal(raw, &item); err != nil {
		return resource.Consumer{}, fmt.Errorf("unmarshal consumers spec: %w", err)
	}

	item.Meta = meta
	item.UID = uid

	return item, nil
}

// ListConsumers 分页列出命名空间下的 Consumer。
func (s *Store) ListConsumers(ctx context.Context, namespace string, params ListParams) ([]resource.Consumer, int64, error) {
	cluster, search, page, pageSize := normalizeListParams(params)
	limit, offset := postgres.PageBounds(page, pageSize)
	like := postgres.LikePattern(search)

	var total int64
	if err := s.pool.QueryRow(ctx, `
		SELECT count(*)
		FROM consumers
		WHERE cluster = $1 AND namespace = $2
		  AND ($3::text IS NULL OR name ILIKE $3 ESCAPE '!' OR display_name ILIKE $3 ESCAPE '!')
	`, cluster, namespace, like).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("count consumers: %w", err)
	}

	rows, err := s.pool.Query(ctx, `
		SELECT cluster, namespace, name, uid, spec, version, spec_revision, created_at, updated_at
		FROM consumers
		WHERE cluster = $1 AND namespace = $2
		  AND ($3::text IS NULL OR name ILIKE $3 ESCAPE '!' OR display_name ILIKE $3 ESCAPE '!')
		ORDER BY created_at DESC, name ASC
		LIMIT $4 OFFSET $5
	`, cluster, namespace, like, limit, offset)
	if err != nil {
		return nil, 0, fmt.Errorf("list consumers: %w", err)
	}

	defer rows.Close()

	var items []resource.Consumer
	for rows.Next() {
		var meta resource.ResourceMeta
		var uid string
		var raw []byte
		if err := rows.Scan(
			&meta.Cluster,
			&meta.Namespace,
			&meta.Name,
			&uid,
			&raw,
			&meta.Version,
			&meta.Revision,
			&meta.CreatedAt,
			&meta.UpdatedAt,
		); err != nil {
			return nil, 0, fmt.Errorf("scan consumers: %w", err)
		}

		var item resource.Consumer
		if err := json.Unmarshal(raw, &item); err != nil {
			return nil, 0, fmt.Errorf("unmarshal consumers spec: %w", err)
		}

		item.Meta = meta
		item.UID = uid
		items = append(items, item)
	}

	return items, total, rows.Err()
}

// UpdateConsumer 按乐观锁版本更新 Consumer。
func (s *Store) UpdateConsumer(ctx context.Context, c resource.Consumer) (resource.Consumer, error) {
	c.Meta.Cluster = gateway.NormalizeCluster(c.Meta.Cluster)
	rawSpec, err := json.Marshal(c)
	if err != nil {
		return resource.Consumer{}, fmt.Errorf("marshal consumer spec: %w", err)
	}

	var outMeta resource.ResourceMeta
	var outUID string
	err = s.inTxNotify(ctx, func(tx pgx.Tx) (int64, error) {
		var query string
		var args []any
		if c.Meta.Version > 0 {
			query = `
				UPDATE consumers
				SET display_name = $4, spec = $5, version = version + 1,
				    spec_revision = nextval('ingate_spec_revision_seq'), updated_at = now()
				WHERE cluster = $1 AND namespace = $2 AND name = $3 AND version = $6
				RETURNING cluster, namespace, name, uid, version, spec_revision, created_at, updated_at
			`
			args = []any{c.Meta.Cluster, c.Meta.Namespace, c.Meta.Name, c.DisplayName, rawSpec, c.Meta.Version}
		} else {
			query = `
				UPDATE consumers
				SET display_name = $4, spec = $5, version = version + 1,
				    spec_revision = nextval('ingate_spec_revision_seq'), updated_at = now()
				WHERE cluster = $1 AND namespace = $2 AND name = $3
				RETURNING cluster, namespace, name, uid, version, spec_revision, created_at, updated_at
			`
			args = []any{c.Meta.Cluster, c.Meta.Namespace, c.Meta.Name, c.DisplayName, rawSpec}
		}

		err := tx.QueryRow(ctx, query, args...).Scan(
			&outMeta.Cluster,
			&outMeta.Namespace,
			&outMeta.Name,
			&outUID,
			&outMeta.Version,
			&outMeta.Revision,
			&outMeta.CreatedAt,
			&outMeta.UpdatedAt,
		)
		if errors.Is(err, pgx.ErrNoRows) {
			if c.Meta.Version > 0 {
				var exists bool
				if checkErr := tx.QueryRow(ctx, `
					SELECT EXISTS(SELECT 1 FROM consumers WHERE cluster = $1 AND namespace = $2 AND name = $3)
				`, c.Meta.Cluster, c.Meta.Namespace, c.Meta.Name).Scan(&exists); checkErr == nil && exists {
					return 0, ErrConflict
				}
			}

			return 0, ErrNotFound
		}

		if err != nil {
			return 0, mapPGError(err, "update consumers")
		}

		return outMeta.Revision, nil
	})
	if err != nil {
		return resource.Consumer{}, err
	}

	c.Meta = outMeta
	c.UID = outUID

	return c, nil
}

// DeleteConsumer 删除 Consumer。
func (s *Store) DeleteConsumer(ctx context.Context, cluster, namespace, name string) error {
	return deleteSpecRow(ctx, s, tableConsumers, cluster, namespace, name)
}

// CreateConsumerKey 创建 ConsumerKey。
func (s *Store) CreateConsumerKey(ctx context.Context, k resource.ConsumerKey) (resource.ConsumerKey, error) {
	k.Meta.Cluster = gateway.NormalizeCluster(k.Meta.Cluster)
	rawSpec, err := json.Marshal(k)
	if err != nil {
		return resource.ConsumerKey{}, fmt.Errorf("marshal consumer key spec: %w", err)
	}

	var outMeta resource.ResourceMeta
	err = s.inTxNotify(ctx, func(tx pgx.Tx) (int64, error) {
		row := tx.QueryRow(ctx, `
			INSERT INTO consumer_keys (cluster, namespace, name, display_name, consumer_name, key_hash, spec)
			VALUES ($1, $2, $3, $4, $5, $6, $7)
			RETURNING cluster, namespace, name, version, spec_revision, created_at, updated_at
		`, k.Meta.Cluster, k.Meta.Namespace, k.Meta.Name, k.DisplayName, k.Consumer, k.KeyHash, rawSpec)

		if err := row.Scan(
			&outMeta.Cluster,
			&outMeta.Namespace,
			&outMeta.Name,
			&outMeta.Version,
			&outMeta.Revision,
			&outMeta.CreatedAt,
			&outMeta.UpdatedAt,
		); err != nil {
			return 0, mapPGError(err, "create consumer key")
		}

		return outMeta.Revision, nil
	})
	if err != nil {
		return resource.ConsumerKey{}, err
	}

	k.Meta = outMeta

	return k, nil
}

// GetConsumerKey 读取单个 ConsumerKey。
func (s *Store) GetConsumerKey(ctx context.Context, cluster, namespace, name string) (resource.ConsumerKey, error) {
	meta, item, err := getSpecRow[resource.ConsumerKey](ctx, s, tableConsumerKeys, cluster, namespace, name)
	if err != nil {
		return resource.ConsumerKey{}, err
	}

	item.Meta = meta

	return item, nil
}

// ListConsumerKeys 按调用方名称与关键词分页列出命名空间下的 ConsumerKey。
func (s *Store) ListConsumerKeys(ctx context.Context, namespace string, params ListParams) ([]resource.ConsumerKey, int64, error) {
	cluster, search, page, pageSize := normalizeListParams(params)
	limit, offset := postgres.PageBounds(page, pageSize)
	like := postgres.LikePattern(search)
	consumer := strings.TrimSpace(params.Consumer)

	var total int64
	if err := s.pool.QueryRow(ctx, `
		SELECT count(*)
		FROM consumer_keys
		WHERE cluster = $1 AND namespace = $2
		  AND ($3 = '' OR consumer_name = $3)
		  AND ($4::text IS NULL OR name ILIKE $4 ESCAPE '!' OR display_name ILIKE $4 ESCAPE '!')
	`, cluster, namespace, consumer, like).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("count consumer_keys: %w", err)
	}

	rows, err := s.pool.Query(ctx, `
		SELECT cluster, namespace, name, spec, version, spec_revision, created_at, updated_at
		FROM consumer_keys
		WHERE cluster = $1 AND namespace = $2
		  AND ($3 = '' OR consumer_name = $3)
		  AND ($4::text IS NULL OR name ILIKE $4 ESCAPE '!' OR display_name ILIKE $4 ESCAPE '!')
		ORDER BY created_at DESC, name ASC
		LIMIT $5 OFFSET $6
	`, cluster, namespace, consumer, like, limit, offset)
	if err != nil {
		return nil, 0, fmt.Errorf("list consumer_keys: %w", err)
	}

	defer rows.Close()

	var items []resource.ConsumerKey
	for rows.Next() {
		var meta resource.ResourceMeta
		var raw []byte
		if err := rows.Scan(
			&meta.Cluster,
			&meta.Namespace,
			&meta.Name,
			&raw,
			&meta.Version,
			&meta.Revision,
			&meta.CreatedAt,
			&meta.UpdatedAt,
		); err != nil {
			return nil, 0, fmt.Errorf("scan consumer_keys: %w", err)
		}

		var item resource.ConsumerKey
		if err := json.Unmarshal(raw, &item); err != nil {
			return nil, 0, fmt.Errorf("unmarshal consumer_keys spec: %w", err)
		}

		item.Meta = meta
		items = append(items, item)
	}

	return items, total, rows.Err()
}

// UpdateConsumerKey 按乐观锁版本更新 ConsumerKey。
func (s *Store) UpdateConsumerKey(ctx context.Context, k resource.ConsumerKey) (resource.ConsumerKey, error) {
	meta, err := updateSpecRow(ctx, s, tableConsumerKeys, k.Meta, k.DisplayName, k)
	if err != nil {
		return resource.ConsumerKey{}, err
	}

	k.Meta = meta

	return k, nil
}

// DeleteConsumerKey 删除 ConsumerKey。
func (s *Store) DeleteConsumerKey(ctx context.Context, cluster, namespace, name string) error {
	return deleteSpecRow(ctx, s, tableConsumerKeys, cluster, namespace, name)
}

func listAllConsumersTx(ctx context.Context, tx pgx.Tx, cluster string) ([]resource.Consumer, error) {
	rows, err := tx.Query(ctx, `
		SELECT cluster, namespace, name, uid, spec, version, spec_revision, created_at, updated_at
		FROM consumers WHERE cluster = $1 ORDER BY namespace ASC, name ASC
	`, cluster)
	if err != nil {
		return nil, fmt.Errorf("load snapshot consumers: %w", err)
	}

	defer rows.Close()

	var out []resource.Consumer
	for rows.Next() {
		var meta resource.ResourceMeta
		var uid string
		var raw []byte
		if err := rows.Scan(
			&meta.Cluster, &meta.Namespace, &meta.Name, &uid,
			&raw, &meta.Version, &meta.Revision, &meta.CreatedAt, &meta.UpdatedAt,
		); err != nil {
			return nil, fmt.Errorf("scan snapshot consumer: %w", err)
		}

		var item resource.Consumer
		if err := json.Unmarshal(raw, &item); err != nil {
			return nil, fmt.Errorf("unmarshal snapshot consumer: %w", err)
		}

		item.Meta = meta
		item.UID = uid
		out = append(out, item)
	}

	return out, rows.Err()
}

func listAllConsumerKeysTx(ctx context.Context, tx pgx.Tx, cluster string) ([]resource.ConsumerKey, error) {
	rows, err := listAllSpecTx[resource.ConsumerKey](ctx, tx, tableConsumerKeys, cluster)
	if err != nil {
		return nil, err
	}

	out := make([]resource.ConsumerKey, len(rows))
	for i, r := range rows {
		r.body.Meta = r.meta
		out[i] = r.body
	}

	return out, nil
}
