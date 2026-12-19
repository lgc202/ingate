// Package configstore 实现控制面声明式配置真源的 PostgreSQL 存取、乐观锁、事务通知与无锁摘要水位加载。
package configstore

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/lgc202/ingate/internal/controlplane/resource"
	"github.com/lgc202/ingate/internal/pkg/crypto"
	"github.com/lgc202/ingate/internal/pkg/db/postgres"
	"github.com/lgc202/ingate/internal/pkg/gateway"
	"github.com/lgc202/ingate/internal/pkg/notifier"
	notifierpg "github.com/lgc202/ingate/internal/pkg/notifier/pg"
)

const (
	migrationVersionTable = "goose_config_version"
	defaultReleaseKeep    = 100
	pgUniqueViolation     = "23505"
)

var (
	// ErrNotFound 表示请求的配置资源不存在。
	ErrNotFound = errors.New("config resource not found")
	// ErrAlreadyExists 表示同集群同命名空间下已存在同名资源或唯一键冲突。
	ErrAlreadyExists = errors.New("config resource already exists")
	// ErrConflict 表示并发更新版本号不匹配（乐观锁冲突）。
	ErrConflict = errors.New("config resource version conflict")
	// ErrInUse 表示目标资源仍被其他资源引用，无法直接删除。
	ErrInUse = errors.New("config resource is referenced by other resources")
)

//go:embed migrations/*.sql
var embeddedMigrations embed.FS

// Watermark 是 configstore 内部计算的不透明配置摘要水位。
// 通过主库覆盖索引查询 (count, bit_xor(spec_revision), max(spec_revision)) 生成，
// 既规避单行计数热锁与 xmin 钉死，也能捕获并发长事务乱序提交的小序号变更。
type Watermark struct {
	Initialized bool
	Count       int64
	XorRevision int64
	MaxRevision int64
}

// ListParams 描述按命名空间、关键词与结构化过滤条件分页检索配置资源的参数。
type ListParams struct {
	Cluster  string
	Query    string
	Page     int
	PageSize int
	Gateway  string
	Backend  string
	Consumer string
	Type     string
}

// ReleaseSnapshot 记录某次发布的不可变配置快照（已剥离明文凭据载荷），用于审计与恢复。
type ReleaseSnapshot struct {
	Cluster   string
	Revision  int64
	Snapshot  resource.Snapshot
	CreatedAt time.Time
}

// Options 配置 configstore 的加密密钥集与变更唤醒器。
type Options struct {
	KeySet         *crypto.KeySet
	KeySetProvider func() *crypto.KeySet
	Notifier       notifier.Notifier
	PGNotifyChan   string
	Logger         *slog.Logger
	MaxReleases    int
}

// Store 封装声明式配置真源的 PostgreSQL 存取。
type Store struct {
	pool           *pgxpool.Pool
	keySet         *crypto.KeySet
	keySetProvider func() *crypto.KeySet
	notifier       notifier.Notifier
	pgNotifyChan   string
	logger         *slog.Logger
	maxReleases    int
}

// Migrate 执行配置真源库的 PostgreSQL Schema 迁移。
func Migrate(ctx context.Context, dsn string) error {
	migrationFS, err := fs.Sub(embeddedMigrations, "migrations")
	if err != nil {
		return fmt.Errorf("load configstore migrations: %w", err)
	}

	return postgres.MigrateFS(ctx, dsn, migrationFS, migrationVersionTable)
}

// New 构造声明式配置真源 Store。
func New(pool *pgxpool.Pool, opts Options) *Store {
	logger := opts.Logger
	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}

	maxReleases := opts.MaxReleases
	if maxReleases <= 0 {
		maxReleases = defaultReleaseKeep
	}

	return &Store{
		pool:           pool,
		keySet:         opts.KeySet,
		keySetProvider: opts.KeySetProvider,
		notifier:       opts.Notifier,
		pgNotifyChan:   opts.PGNotifyChan,
		logger:         logger,
		maxReleases:    maxReleases,
	}
}

// LoadIfChanged 对比主库配置摘要水位；无变化时直接返回 false，变化时加载该集群完整快照。
func (s *Store) LoadIfChanged(ctx context.Context, cluster string, last Watermark) (resource.Snapshot, Watermark, bool, error) {
	cluster = gateway.NormalizeCluster(cluster)

	current, err := s.queryWatermark(ctx, cluster)
	if err != nil {
		return resource.Snapshot{}, Watermark{}, false, err
	}

	if last.Initialized && current == last {
		return resource.Snapshot{}, current, false, nil
	}

	snapshot, err := s.LoadSnapshot(ctx, cluster, current.MaxRevision)
	if err != nil {
		return resource.Snapshot{}, Watermark{}, false, err
	}

	return snapshot, current, true, nil
}

// LoadSnapshot 读取指定集群在一致性只读事务内的完整资源快照。
func (s *Store) LoadSnapshot(ctx context.Context, cluster string, revision int64) (resource.Snapshot, error) {
	cluster = gateway.NormalizeCluster(cluster)
	snap := resource.Snapshot{
		Cluster:  cluster,
		Revision: revision,
	}

	err := postgres.ReadOnlyTx(ctx, s.pool, func(tx pgx.Tx) error {
		var txErr error
		if snap.Namespaces, txErr = listAllNamespacesTx(ctx, tx, cluster); txErr != nil {
			return txErr
		}

		if snap.Credentials, txErr = s.listAllCredentialsTx(ctx, tx, cluster); txErr != nil {
			return txErr
		}

		if snap.Gateways, txErr = listAllGatewaysTx(ctx, tx, cluster); txErr != nil {
			return txErr
		}

		if snap.Backends, txErr = listAllBackendsTx(ctx, tx, cluster); txErr != nil {
			return txErr
		}

		if snap.AIBackends, txErr = listAllAIBackendsTx(ctx, tx, cluster); txErr != nil {
			return txErr
		}

		if snap.MCPBackends, txErr = listAllMCPBackendsTx(ctx, tx, cluster); txErr != nil {
			return txErr
		}

		if snap.HTTPRoutes, txErr = listAllHTTPRoutesTx(ctx, tx, cluster); txErr != nil {
			return txErr
		}

		if snap.ModelRoutes, txErr = listAllModelRoutesTx(ctx, tx, cluster); txErr != nil {
			return txErr
		}

		if snap.MCPRoutes, txErr = listAllMCPRoutesTx(ctx, tx, cluster); txErr != nil {
			return txErr
		}

		if snap.Consumers, txErr = listAllConsumersTx(ctx, tx, cluster); txErr != nil {
			return txErr
		}

		if snap.ConsumerKeys, txErr = listAllConsumerKeysTx(ctx, tx, cluster); txErr != nil {
			return txErr
		}

		if snap.AccountRules, txErr = listAllAccountRulesTx(ctx, tx, cluster); txErr != nil {
			return txErr
		}

		if snap.BlockedAccounts, txErr = listAllBlockedAccountsTx(ctx, tx, cluster); txErr != nil {
			return txErr
		}

		if snap.ModelPricings, txErr = listAllModelPricingsTx(ctx, tx, cluster); txErr != nil {
			return txErr
		}

		if snap.BudgetPolicies, txErr = listAllBudgetPoliciesTx(ctx, tx, cluster); txErr != nil {
			return txErr
		}

		return nil
	})
	if err != nil {
		return resource.Snapshot{}, err
	}

	return snap, nil
}

// SaveReleaseSnapshot 持久化一份脱敏发布快照（显式剥离全部凭据明文载荷），并按 maxReleases 上限清理陈旧版本。
func (s *Store) SaveReleaseSnapshot(ctx context.Context, snap resource.Snapshot) error {
	cluster := gateway.NormalizeCluster(snap.Cluster)
	sanitized := stripSnapshotCredentialPayloads(snap)
	payload, err := json.Marshal(sanitized)
	if err != nil {
		return fmt.Errorf("marshal release snapshot: %w", err)
	}

	_, err = s.pool.Exec(ctx, `
		INSERT INTO release_snapshots (cluster, revision, payload)
		VALUES ($1, $2, $3)
		ON CONFLICT (cluster, revision) DO NOTHING
	`, cluster, snap.Revision, payload)
	if err != nil {
		return fmt.Errorf("save release snapshot: %w", err)
	}

	_, err = s.pool.Exec(ctx, `
		DELETE FROM release_snapshots
		WHERE cluster = $1 AND id NOT IN (
			SELECT id FROM release_snapshots
			WHERE cluster = $1
			ORDER BY revision DESC
			LIMIT $2
		)
	`, cluster, s.maxReleases)
	if err != nil {
		return fmt.Errorf("prune old release snapshots: %w", err)
	}

	return nil
}

// GetReleaseSnapshot 按集群与版本号读取不可变发布快照（仅包含非敏感元数据）。
func (s *Store) GetReleaseSnapshot(ctx context.Context, cluster string, revision int64) (ReleaseSnapshot, error) {
	cluster = gateway.NormalizeCluster(cluster)

	var out ReleaseSnapshot
	var raw []byte
	err := s.pool.QueryRow(ctx, `
		SELECT cluster, revision, payload, created_at
		FROM release_snapshots
		WHERE cluster = $1 AND revision = $2
	`, cluster, revision).Scan(&out.Cluster, &out.Revision, &raw, &out.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return ReleaseSnapshot{}, ErrNotFound
	}

	if err != nil {
		return ReleaseSnapshot{}, fmt.Errorf("get release snapshot: %w", err)
	}

	if err := json.Unmarshal(raw, &out.Snapshot); err != nil {
		return ReleaseSnapshot{}, fmt.Errorf("unmarshal release snapshot: %w", err)
	}

	return out, nil
}

func (s *Store) queryWatermark(ctx context.Context, cluster string) (Watermark, error) {
	var wm Watermark
	wm.Initialized = true

	err := s.pool.QueryRow(ctx, `
		WITH all_revs AS (
			SELECT spec_revision FROM namespaces WHERE cluster = $1
			UNION ALL SELECT spec_revision FROM credentials WHERE cluster = $1
			UNION ALL SELECT spec_revision FROM gateways WHERE cluster = $1
			UNION ALL SELECT spec_revision FROM backends WHERE cluster = $1
			UNION ALL SELECT spec_revision FROM ai_backends WHERE cluster = $1
			UNION ALL SELECT spec_revision FROM mcp_backends WHERE cluster = $1
			UNION ALL SELECT spec_revision FROM http_routes WHERE cluster = $1
			UNION ALL SELECT spec_revision FROM model_routes WHERE cluster = $1
			UNION ALL SELECT spec_revision FROM mcp_routes WHERE cluster = $1
			UNION ALL SELECT spec_revision FROM consumers WHERE cluster = $1
			UNION ALL SELECT spec_revision FROM consumer_keys WHERE cluster = $1
			UNION ALL SELECT spec_revision FROM account_rules WHERE cluster = $1
			UNION ALL SELECT spec_revision FROM blocked_accounts WHERE cluster = $1
			UNION ALL SELECT spec_revision FROM model_pricings WHERE cluster = $1
			UNION ALL SELECT spec_revision FROM budget_policies WHERE cluster = $1
		)
		SELECT count(*), COALESCE(bit_xor(spec_revision), 0), COALESCE(max(spec_revision), 0)
		FROM all_revs
	`, cluster).Scan(&wm.Count, &wm.XorRevision, &wm.MaxRevision)
	if err != nil {
		return Watermark{}, fmt.Errorf("query config watermark: %w", err)
	}

	return wm, nil
}

func (s *Store) inTxNotify(ctx context.Context, fn func(pgx.Tx) (int64, error)) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin config transaction: %w", err)
	}

	defer func() { _ = tx.Rollback(ctx) }()

	rev, err := fn(tx)
	if err != nil {
		return err
	}

	if s.pgNotifyChan != "" {
		if err := notifierpg.NotifyTx(ctx, tx, s.pgNotifyChan, strconv.FormatInt(rev, 10)); err != nil {
			return err
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit config transaction: %w", err)
	}

	// PG 模式已在事务内完成 pg_notify；Redis/Memory 模式在提交后做 best-effort 唤醒。
	if s.pgNotifyChan == "" && s.notifier != nil {
		if err := s.notifier.Notify(ctx); err != nil {
			s.logger.WarnContext(ctx, "post-commit config notification failed", "revision", rev, "error", err)
		}
	}

	return nil
}

func (s *Store) currentKeySet() *crypto.KeySet {
	if s.keySetProvider != nil {
		if ks := s.keySetProvider(); ks != nil {
			return ks
		}
	}

	return s.keySet
}

func stripSnapshotCredentialPayloads(snap resource.Snapshot) resource.Snapshot {
	if len(snap.Credentials) == 0 {
		return snap
	}

	out := snap
	out.Credentials = slices.Clone(snap.Credentials)
	for i := range out.Credentials {
		out.Credentials[i].Payload = nil
	}

	return out
}

func nextRevisionTx(ctx context.Context, tx pgx.Tx) (int64, error) {
	var rev int64
	if err := tx.QueryRow(ctx, `SELECT nextval('ingate_spec_revision_seq')`).Scan(&rev); err != nil {
		return 0, fmt.Errorf("advance spec revision: %w", err)
	}

	return rev, nil
}

func mapPGError(err error, op string) error {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == pgUniqueViolation {
		return fmt.Errorf("%w: %w", ErrAlreadyExists, err)
	}

	return fmt.Errorf("%s: %w", op, err)
}

func normalizeListParams(p ListParams) (string, string, int, int) {
	cluster := gateway.NormalizeCluster(p.Cluster)
	query := strings.TrimSpace(p.Query)
	page := max(p.Page, 1)
	pageSize := p.PageSize
	if pageSize <= 0 || pageSize > 200 {
		pageSize = 20
	}

	return cluster, query, page, pageSize
}
