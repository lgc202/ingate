// Package controlplane 是 ingate-control-plane 的组合根，按 roleMask 装配 api、xds 与 analyzer 角色。
package controlplane

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	goredis "github.com/redis/go-redis/v9"

	"github.com/lgc202/ingate/internal/controlplane/store/configstore"
	"github.com/lgc202/ingate/internal/controlplane/store/obsstore"
	"github.com/lgc202/ingate/internal/controlplane/store/opsstore"
	"github.com/lgc202/ingate/internal/pkg/crypto"
	chdb "github.com/lgc202/ingate/internal/pkg/db/clickhouse"
	"github.com/lgc202/ingate/internal/pkg/db/postgres"
	"github.com/lgc202/ingate/internal/pkg/notifier"
	notifiermem "github.com/lgc202/ingate/internal/pkg/notifier/memory"
	notifierpg "github.com/lgc202/ingate/internal/pkg/notifier/pg"
	notifierredis "github.com/lgc202/ingate/internal/pkg/notifier/redis"
	"github.com/lgc202/ingate/internal/pkg/serve"
)

// RoleMask 表示控制面启用的子角色位掩码。
type RoleMask uint8

const (
	// RoleAPI 启用 Admin API HTTP 与静态 Console 服务。
	RoleAPI RoleMask = 1 << iota
	// RoleXDS 启用配置调谐器、Delta ADS 与控制心跳服务。
	RoleXDS
	// RoleAnalyzer 启用异步 API 资产与账号分析器。
	RoleAnalyzer

	// RoleAll 单机默认模式启用 api + xds（analyzer 按需显式开启或独立 Pod 部署）。
	RoleAll = RoleAPI | RoleXDS
)

// RunOptions 配置控制面进程的角色掩码与可选 DB-less 声明式配置文件路径。
type RunOptions struct {
	Roles           RoleMask
	DeclarativeFile string
	AutoMigrate     bool
	Logger          *slog.Logger
}

// ParseRoles 将逗号分隔的 --role 标志解析为 RoleMask。
func ParseRoles(raw string) (RoleMask, error) {
	trimmed := strings.TrimSpace(strings.ToLower(raw))
	if trimmed == "" || trimmed == "all" {
		return RoleAll, nil
	}

	var mask RoleMask
	for part := range strings.SplitSeq(trimmed, ",") {
		switch strings.TrimSpace(part) {
		case "all":
			mask |= RoleAll
		case "api":
			mask |= RoleAPI
		case "xds":
			mask |= RoleXDS
		case "analyzer":
			mask |= RoleAnalyzer
		case "":
		default:
			return 0, fmt.Errorf("unknown control plane role %q (allowed: all, api, xds, analyzer)", part)
		}
	}

	if mask == 0 {
		return 0, errors.New("at least one control plane role must be selected")
	}

	return mask, nil
}

// Has 判断掩码是否包含指定角色。
func (m RoleMask) Has(role RoleMask) bool {
	return m&role != 0
}

// Migrate 执行控制面双域（configstore 与 opsstore）PostgreSQL Schema 迁移。
func Migrate(ctx context.Context, cfg Config) error {
	if cfg.Database.ConfigDSN == "" {
		return errors.New("database.configDSN is required for migrate")
	}

	if err := configstore.Migrate(ctx, cfg.Database.ConfigDSN); err != nil {
		return fmt.Errorf("migrate configstore: %w", err)
	}

	opsDSN := cfg.Database.OpsDSN
	if opsDSN == "" {
		opsDSN = cfg.Database.ConfigDSN
	}

	if err := opsstore.Migrate(ctx, opsDSN); err != nil {
		return fmt.Errorf("migrate opsstore: %w", err)
	}

	return nil
}

// Run 按 roleMask 装配并运行 ingate-control-plane，直至 ctx 取消或任一核心 Runner 异常退出。
func Run(ctx context.Context, cfg Config, opts RunOptions) (retErr error) {
	logger := opts.Logger
	if logger == nil {
		logger = slog.Default()
	}

	roles := opts.Roles
	if roles == 0 {
		roles = RoleAll
	}

	dbLess := opts.DeclarativeFile != ""
	if err := cfg.Validate(dbLess); err != nil {
		return err
	}

	var closers []func() error
	defer func() {
		for i := len(closers) - 1; i >= 0; i-- {
			retErr = errors.Join(retErr, closers[i]())
		}
	}()

	var (
		cfgStore    *configstore.Store
		opsStore    *opsstore.Store
		obsStore    *obsstore.Store
		bus         notifier.Notifier
		pgChan      string
		keyReloader *crypto.KeySetReloader
	)

	if !dbLess {
		if opts.AutoMigrate {
			if err := Migrate(ctx, cfg); err != nil {
				return err
			}
		}

		cfgPool, err := openPGPool(ctx, cfg.Database.ConfigDSN, cfg.Database, true)
		if err != nil {
			return fmt.Errorf("open configstore pool: %w", err)
		}

		closers = append(closers, func() error { cfgPool.Close(); return nil })

		bus, pgChan, closers, err = initNotifier(cfg, cfgPool, logger, closers)
		if err != nil {
			return err
		}

		var keySet *crypto.KeySet
		var keyProvider func() *crypto.KeySet
		if cfg.Crypto.KeyFile != "" {
			keyReloader, err = crypto.NewKeySetReloader(cfg.Crypto.KeyFile, cfg.Crypto.ReloadIntervalDuration(), logger)
			if err != nil {
				return fmt.Errorf("load crypto key file: %w", err)
			}

			keyProvider = keyReloader.Current
		} else {
			keySet, err = loadCryptoKeySet(cfg.Crypto)
			if err != nil {
				return err
			}
		}

		cfgStore = configstore.New(cfgPool, configstore.Options{
			KeySet:         keySet,
			KeySetProvider: keyProvider,
			Notifier:       bus,
			PGNotifyChan:   pgChan,
			Logger:         logger,
		})

		opsPool := cfgPool
		if cfg.Database.OpsDSN != "" && cfg.Database.OpsDSN != cfg.Database.ConfigDSN {
			opsPool, err = openPGPool(ctx, cfg.Database.OpsDSN, cfg.Database, false)
			if err != nil {
				return fmt.Errorf("open opsstore pool: %w", err)
			}

			closers = append(closers, func() error { opsPool.Close(); return nil })
		}

		opsStore = opsstore.New(opsPool)

		if len(cfg.ClickHouse.Addresses) > 0 {
			chConn, err := chdb.Open(chdb.Config{
				Addresses: cfg.ClickHouse.Addresses,
				Database:  cfg.ClickHouse.Database,
				Username:  cfg.ClickHouse.Username,
				Password:  cfg.ClickHouse.Password,
			})
			if err != nil {
				return fmt.Errorf("open clickhouse reader: %w", err)
			}

			closers = append(closers, chConn.Close)
			obsStore = obsstore.New(chConn)
		}
	}

	var (
		runners        []serve.Runner
		readinessCheck func() error
	)

	if roles.Has(RoleXDS) {
		xdsRunners, readyFn, err := wireXDS(ctx, cfg, opts, cfgStore, opsStore, bus, logger)
		if err != nil {
			return err
		}

		runners = append(runners, xdsRunners...)
		readinessCheck = readyFn
	}

	if roles.Has(RoleAPI) {
		adminRunners, adminCloser, err := wireAdmin(ctx, cfg, dbLess, cfgStore, opsStore, obsStore, readinessCheck, logger)
		if err != nil {
			return err
		}

		if adminCloser != nil {
			closers = append(closers, adminCloser)
		}

		runners = append(runners, adminRunners...)
	}

	if keyReloader != nil {
		runners = append(runners, keyReloader)
	}

	if roles.Has(RoleAnalyzer) {
		anRunner, anCloser, err := wireAnalyzer(cfg, obsStore, opsStore, logger)
		if err != nil {
			return err
		}

		if anCloser != nil {
			closers = append(closers, anCloser)
		}

		runners = append(runners, anRunner)
	}

	return serve.Run(ctx, runners...)
}

func initNotifier(
	cfg Config,
	cfgPool *pgxpool.Pool,
	logger *slog.Logger,
	closers []func() error,
) (notifier.Notifier, string, []func() error, error) {
	switch strings.ToLower(cfg.Notifier.Driver) {
	case "", "memory":
		return notifiermem.New(), "", closers, nil
	case "pg", "postgres":
		return notifierpg.New(cfgPool, cfg.Notifier.Channel, logger), cfg.Notifier.Channel, closers, nil
	case "redis":
		if cfg.Notifier.RedisAddr == "" {
			return nil, "", closers, errors.New("notifier.redisAddr is required when notifier.driver is redis")
		}

		client := goredis.NewClient(&goredis.Options{
			Addr:     cfg.Notifier.RedisAddr,
			Password: cfg.Notifier.RedisPass,
		})
		closers = append(closers, client.Close)

		return notifierredis.New(client, cfg.Notifier.Channel, logger), "", closers, nil
	default:
		return nil, "", closers, fmt.Errorf("unsupported notifier driver %q", cfg.Notifier.Driver)
	}
}

func loadCryptoKeySet(cfg CryptoConfig) (*crypto.KeySet, error) {
	if len(cfg.KeysBase64) == 0 {
		return nil, nil
	}

	keys := make(map[string][]byte, len(cfg.KeysBase64))
	for id, encoded := range cfg.KeysBase64 {
		raw, err := base64.StdEncoding.DecodeString(encoded)
		if err != nil {
			return nil, fmt.Errorf("decode crypto key %q: %w", id, err)
		}

		keys[id] = raw
	}

	return crypto.NewKeySet(cfg.ActiveKeyID, keys)
}

func openPGPool(ctx context.Context, dsn string, dbCfg DatabaseConfig, withIdleTxTimeout bool) (*pgxpool.Pool, error) {
	pgCfg := postgres.Config{
		DSN:                   dsn,
		MaxConnections:        dbCfg.MaxConnections,
		MinConnections:        dbCfg.MinConnections,
		ConnectionMaxLifetime: 30 * time.Minute,
		ConnectionMaxIdleTime: 5 * time.Minute,
	}

	var opts []postgres.OpenOption
	if withIdleTxTimeout && dbCfg.IdleInTransactionMillis > 0 {
		opts = append(opts, postgres.WithIdleInTransactionTimeout(time.Duration(dbCfg.IdleInTransactionMillis)*time.Millisecond))
	}

	return postgres.Open(ctx, pgCfg, opts...)
}
