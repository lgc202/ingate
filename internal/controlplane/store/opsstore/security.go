package opsstore

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/lgc202/ingate/internal/pkg/db/postgres"
	"github.com/lgc202/ingate/internal/pkg/gateway"
)

// APIAsset 表示持久化在 opsstore 中的 API 资产目录条目。
type APIAsset struct {
	Cluster        string
	Namespace      string
	Host           string
	Method         string
	PathTemplate   string
	SampleCount    int64
	ErrorCount     int64
	SuspectedLogin bool
	SuggestedRule  string
	FirstSeenAt    time.Time
	LastSeenAt     time.Time
}

// AccountProfile 表示持久化在 opsstore 中的业务账号流量画像条目。
type AccountProfile struct {
	Cluster       string
	Namespace     string
	Principal     string
	TotalRequests int64
	ErrorRequests int64
	LastPath      string
	LastSeenAt    time.Time
}

// UpsertAPIAssets 批量聚合写入 analyzer 发现的 API 资产目录条目。
func (s *Store) UpsertAPIAssets(ctx context.Context, assets []APIAsset) error {
	if len(assets) == 0 {
		return nil
	}

	batch := &pgx.Batch{}
	for _, a := range assets {
		cluster := gateway.NormalizeCluster(a.Cluster)
		ns := normalizeNamespace(a.Namespace)
		now := time.Now().UTC()
		firstSeen := a.FirstSeenAt
		if firstSeen.IsZero() {
			firstSeen = now
		}

		lastSeen := a.LastSeenAt
		if lastSeen.IsZero() {
			lastSeen = now
		}

		batch.Queue(`
			INSERT INTO api_assets (cluster, namespace, host, method, path_template, sample_count, error_count, suspected_login, suggested_rule, first_seen_at, last_seen_at)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)
			ON CONFLICT (cluster, namespace, host, method, path_template) DO UPDATE SET
				sample_count = api_assets.sample_count + EXCLUDED.sample_count,
				error_count = api_assets.error_count + EXCLUDED.error_count,
				suspected_login = api_assets.suspected_login OR EXCLUDED.suspected_login,
				suggested_rule = CASE WHEN EXCLUDED.suggested_rule <> '' THEN EXCLUDED.suggested_rule ELSE api_assets.suggested_rule END,
				last_seen_at = GREATEST(api_assets.last_seen_at, EXCLUDED.last_seen_at)
		`, cluster, ns, a.Host, a.Method, a.PathTemplate, a.SampleCount, a.ErrorCount, a.SuspectedLogin, a.SuggestedRule, firstSeen, lastSeen)
	}

	results := s.pool.SendBatch(ctx, batch)
	defer func() { _ = results.Close() }()

	for range assets {
		if _, err := results.Exec(); err != nil {
			return fmt.Errorf("upsert api asset: %w", err)
		}
	}

	return nil
}

// ListAPIAssets 按关键词分页列出指定命名空间下已发现的 API 资产清单。
func (s *Store) ListAPIAssets(ctx context.Context, namespace string, params ListParams) ([]APIAsset, int64, error) {
	cluster := gateway.NormalizeCluster(params.Cluster)
	ns := normalizeNamespace(namespace)
	limit, offset := postgres.PageBounds(params.Page, params.PageSize)
	like := postgres.LikePattern(strings.TrimSpace(params.Query))

	var total int64
	if err := s.pool.QueryRow(ctx, `
		SELECT count(*)
		FROM api_assets
		WHERE cluster = $1 AND namespace = $2
		  AND ($3::text IS NULL OR host ILIKE $3 ESCAPE '!' OR path_template ILIKE $3 ESCAPE '!')
	`, cluster, ns, like).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("count api assets: %w", err)
	}

	rows, err := s.pool.Query(ctx, `
		SELECT cluster, namespace, host, method, path_template, sample_count, error_count, suspected_login, suggested_rule, first_seen_at, last_seen_at
		FROM api_assets
		WHERE cluster = $1 AND namespace = $2
		  AND ($3::text IS NULL OR host ILIKE $3 ESCAPE '!' OR path_template ILIKE $3 ESCAPE '!')
		ORDER BY suspected_login DESC, sample_count DESC, last_seen_at DESC
		LIMIT $4 OFFSET $5
	`, cluster, ns, like, limit, offset)
	if err != nil {
		return nil, 0, fmt.Errorf("list api assets: %w", err)
	}

	defer rows.Close()

	var items []APIAsset
	for rows.Next() {
		var a APIAsset
		if err := rows.Scan(
			&a.Cluster, &a.Namespace, &a.Host, &a.Method, &a.PathTemplate,
			&a.SampleCount, &a.ErrorCount, &a.SuspectedLogin, &a.SuggestedRule,
			&a.FirstSeenAt, &a.LastSeenAt,
		); err != nil {
			return nil, 0, fmt.Errorf("scan api asset: %w", err)
		}

		items = append(items, a)
	}

	return items, total, rows.Err()
}

// UpsertAccountProfiles 批量聚合写入业务账号访问画像（封禁状态由 configstore.blocked_accounts 独立管理）。
func (s *Store) UpsertAccountProfiles(ctx context.Context, profiles []AccountProfile) error {
	if len(profiles) == 0 {
		return nil
	}

	batch := &pgx.Batch{}
	for _, p := range profiles {
		cluster := gateway.NormalizeCluster(p.Cluster)
		ns := normalizeNamespace(p.Namespace)
		lastSeen := p.LastSeenAt
		if lastSeen.IsZero() {
			lastSeen = time.Now().UTC()
		}

		batch.Queue(`
			INSERT INTO account_profiles (cluster, namespace, principal, total_requests, error_requests, last_path, last_seen_at)
			VALUES ($1, $2, $3, $4, $5, $6, $7)
			ON CONFLICT (cluster, namespace, principal) DO UPDATE SET
				total_requests = account_profiles.total_requests + EXCLUDED.total_requests,
				error_requests = account_profiles.error_requests + EXCLUDED.error_requests,
				last_path = CASE WHEN EXCLUDED.last_path <> '' THEN EXCLUDED.last_path ELSE account_profiles.last_path END,
				last_seen_at = GREATEST(account_profiles.last_seen_at, EXCLUDED.last_seen_at)
		`, cluster, ns, p.Principal, p.TotalRequests, p.ErrorRequests, p.LastPath, lastSeen)
	}

	results := s.pool.SendBatch(ctx, batch)
	defer func() { _ = results.Close() }()

	for range profiles {
		if _, err := results.Exec(); err != nil {
			return fmt.Errorf("upsert account profile: %w", err)
		}
	}

	return nil
}

// ListAccountProfiles 按关键词分页列出指定命名空间下的账号画像列表。
func (s *Store) ListAccountProfiles(ctx context.Context, namespace string, params ListParams) ([]AccountProfile, int64, error) {
	cluster := gateway.NormalizeCluster(params.Cluster)
	ns := normalizeNamespace(namespace)
	limit, offset := postgres.PageBounds(params.Page, params.PageSize)
	like := postgres.LikePattern(strings.TrimSpace(params.Query))

	var total int64
	if err := s.pool.QueryRow(ctx, `
		SELECT count(*)
		FROM account_profiles
		WHERE cluster = $1 AND namespace = $2
		  AND ($3::text IS NULL OR principal ILIKE $3 ESCAPE '!' OR last_path ILIKE $3 ESCAPE '!')
	`, cluster, ns, like).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("count account profiles: %w", err)
	}

	rows, err := s.pool.Query(ctx, `
		SELECT cluster, namespace, principal, total_requests, error_requests, last_path, last_seen_at
		FROM account_profiles
		WHERE cluster = $1 AND namespace = $2
		  AND ($3::text IS NULL OR principal ILIKE $3 ESCAPE '!' OR last_path ILIKE $3 ESCAPE '!')
		ORDER BY total_requests DESC, last_seen_at DESC
		LIMIT $4 OFFSET $5
	`, cluster, ns, like, limit, offset)
	if err != nil {
		return nil, 0, fmt.Errorf("list account profiles: %w", err)
	}

	defer rows.Close()

	var items []AccountProfile
	for rows.Next() {
		var p AccountProfile
		if err := rows.Scan(
			&p.Cluster, &p.Namespace, &p.Principal, &p.TotalRequests,
			&p.ErrorRequests, &p.LastPath, &p.LastSeenAt,
		); err != nil {
			return nil, 0, fmt.Errorf("scan account profile: %w", err)
		}

		items = append(items, p)
	}

	return items, total, rows.Err()
}

// GetAccountProfile 读取单个业务账号的遥测画像；若无历史流量记录则返回零值画像。
func (s *Store) GetAccountProfile(ctx context.Context, cluster, namespace, principal string) (AccountProfile, error) {
	cluster = gateway.NormalizeCluster(cluster)
	ns := normalizeNamespace(namespace)

	var p AccountProfile
	err := s.pool.QueryRow(ctx, `
		SELECT cluster, namespace, principal, total_requests, error_requests, last_path, last_seen_at
		FROM account_profiles
		WHERE cluster = $1 AND namespace = $2 AND principal = $3
	`, cluster, ns, principal).Scan(
		&p.Cluster, &p.Namespace, &p.Principal, &p.TotalRequests,
		&p.ErrorRequests, &p.LastPath, &p.LastSeenAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return AccountProfile{
			Cluster:   cluster,
			Namespace: ns,
			Principal: principal,
		}, nil
	}

	if err != nil {
		return AccountProfile{}, fmt.Errorf("get account profile: %w", err)
	}

	return p, nil
}
