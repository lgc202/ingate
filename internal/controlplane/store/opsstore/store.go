// Package opsstore 实现控制面高频运维数据（管理员账户、PG 会话、资源 Status、数据面节点收敛态、安全遥测与费用账本）的 PostgreSQL 存取。
//
// 本包使用独立的 ops_dsn（缺省复用 config_dsn 独立连接池），确保高频写入与 VACUUM 不拖垮配置真源。
package opsstore

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/lgc202/ingate/internal/controlplane/resource"
	"github.com/lgc202/ingate/internal/pkg/db/postgres"
	"github.com/lgc202/ingate/internal/pkg/gateway"
)

const (
	migrationVersionTable = "goose_ops_version"
	pgUniqueViolation     = "23505"
)

var (
	// ErrNotFound 表示请求的账户或会话记录不存在。
	ErrNotFound = errors.New("ops record not found")
	// ErrAlreadyExists 表示用户名已存在。
	ErrAlreadyExists = errors.New("ops record already exists")
)

//go:embed migrations/*.sql
var embeddedMigrations embed.FS

// ListParams 描述运维遥测目录的分页与关键词筛选参数。
type ListParams struct {
	Cluster  string
	Query    string
	Page     int
	PageSize int
}

// NodeStatus 记录数据面节点的最新配置收敛与降级状态。
type NodeStatus struct {
	Cluster           string
	NodeID            string
	Role              string
	AppliedRevision   int64
	Acked             bool
	NackReason        string
	RateLimitDegraded bool
	LastSeenAt        time.Time
}

// Store 封装运维域 PostgreSQL 存取。
type Store struct {
	pool *pgxpool.Pool
}

// Migrate 执行运维域 PostgreSQL Schema 迁移。
func Migrate(ctx context.Context, dsn string) error {
	migrationFS, err := fs.Sub(embeddedMigrations, "migrations")
	if err != nil {
		return fmt.Errorf("load opsstore migrations: %w", err)
	}

	return postgres.MigrateFS(ctx, dsn, migrationFS, migrationVersionTable)
}

// New 构造运维域 Store。
func New(pool *pgxpool.Pool) *Store {
	return &Store{pool: pool}
}

// UpsertResourceStatus 旁路写入资源观测状态，绝不触碰 configstore 与 spec_revision。
func (s *Store) UpsertResourceStatus(ctx context.Context, cluster string, kind resource.Kind, namespace, name string, status any) error {
	cluster = gateway.NormalizeCluster(cluster)
	raw, err := json.Marshal(status)
	if err != nil {
		return fmt.Errorf("marshal resource status: %w", err)
	}

	_, err = s.pool.Exec(ctx, `
		INSERT INTO resource_statuses (cluster, kind, namespace, name, status, updated_at)
		VALUES ($1, $2, $3, $4, $5, now())
		ON CONFLICT (cluster, kind, namespace, name) DO UPDATE SET
			status = EXCLUDED.status,
			updated_at = now()
	`, cluster, string(kind), namespace, name, raw)
	if err != nil {
		return fmt.Errorf("upsert resource status: %w", err)
	}

	return nil
}

// UpsertNodeStatuses 批量落盘节流聚合后的数据面节点收敛状态。
func (s *Store) UpsertNodeStatuses(ctx context.Context, statuses []NodeStatus) error {
	if len(statuses) == 0 {
		return nil
	}

	batch := &pgx.Batch{}
	for _, st := range statuses {
		cluster := gateway.NormalizeCluster(st.Cluster)
		lastSeen := st.LastSeenAt
		if lastSeen.IsZero() {
			lastSeen = time.Now().UTC()
		}

		batch.Queue(`
			INSERT INTO node_statuses (cluster, node_id, role, applied_revision, acked, nack_reason, ratelimit_degraded, last_seen_at)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
			ON CONFLICT (cluster, node_id) DO UPDATE SET
				role = EXCLUDED.role,
				applied_revision = EXCLUDED.applied_revision,
				acked = EXCLUDED.acked,
				nack_reason = EXCLUDED.nack_reason,
				ratelimit_degraded = EXCLUDED.ratelimit_degraded,
				last_seen_at = EXCLUDED.last_seen_at
		`, cluster, st.NodeID, st.Role, st.AppliedRevision, st.Acked, st.NackReason, st.RateLimitDegraded, lastSeen)
	}

	results := s.pool.SendBatch(ctx, batch)
	defer func() { _ = results.Close() }()

	for range statuses {
		if _, err := results.Exec(); err != nil {
			return fmt.Errorf("upsert node status: %w", err)
		}
	}

	return nil
}

// ListNodeStatuses 查询指定集群内所有数据面节点的最新收敛态。
func (s *Store) ListNodeStatuses(ctx context.Context, cluster string) ([]NodeStatus, error) {
	cluster = gateway.NormalizeCluster(cluster)
	rows, err := s.pool.Query(ctx, `
		SELECT cluster, node_id, role, applied_revision, acked, nack_reason, ratelimit_degraded, last_seen_at
		FROM node_statuses
		WHERE cluster = $1
		ORDER BY node_id ASC
	`, cluster)
	if err != nil {
		return nil, fmt.Errorf("list node statuses: %w", err)
	}

	defer rows.Close()

	var items []NodeStatus
	for rows.Next() {
		var st NodeStatus
		if err := rows.Scan(
			&st.Cluster, &st.NodeID, &st.Role, &st.AppliedRevision,
			&st.Acked, &st.NackReason, &st.RateLimitDegraded, &st.LastSeenAt,
		); err != nil {
			return nil, fmt.Errorf("scan node status: %w", err)
		}

		items = append(items, st)
	}

	return items, rows.Err()
}

func normalizeNamespace(namespace string) string {
	if namespace == "" {
		return "default"
	}

	return namespace
}
