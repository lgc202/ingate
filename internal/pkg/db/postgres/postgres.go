// Package postgres 提供控制面 PostgreSQL 的连接池初始化、Schema 迁移、事务与查询辅助。
package postgres

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	pkgconf "github.com/lgc202/ingate/internal/pkg/conf"
)

// Open 配置 PostgreSQL 原生连接池，但不执行网络探测或数据库迁移。
// 调用方负责使用带超时的 Context 调用 Ping 验证可用性，并在停止时调用 Close。
func Open(ctx context.Context, config *pkgconf.Postgres) (*pgxpool.Pool, error) {
	if err := validateConfig(config); err != nil {
		return nil, err
	}

	poolConfig, err := pgxpool.ParseConfig(config.GetDsn())
	if err != nil {
		return nil, fmt.Errorf("parse PostgreSQL DSN: %w", err)
	}

	poolConfig.MaxConns = config.GetMaxConnections()
	poolConfig.MinConns = config.GetMinConnections()
	poolConfig.MaxConnLifetime = config.GetConnectionMaxLifetime().AsDuration()
	poolConfig.MaxConnIdleTime = config.GetConnectionMaxIdleTime().AsDuration()

	pool, err := pgxpool.NewWithConfig(ctx, poolConfig)
	if err != nil {
		return nil, fmt.Errorf("create PostgreSQL pool: %w", err)
	}

	return pool, nil
}

// ParseConfig 解析 PostgreSQL DSN，不建立连接，供迁移等需要原生配置的场景复用。
func ParseConfig(dsn string) (*pgx.ConnConfig, error) {
	if dsn == "" {
		return nil, errors.New("PostgreSQL DSN is required")
	}

	config, err := pgx.ParseConfig(dsn)
	if err != nil {
		return nil, fmt.Errorf("parse PostgreSQL DSN: %w", err)
	}

	return config, nil
}

func validateConfig(config *pkgconf.Postgres) error {
	switch {
	case config.GetDsn() == "":
		return errors.New("PostgreSQL DSN is required")
	case config.GetMaxConnections() <= 0:
		return errors.New("PostgreSQL max connections must be positive")
	case config.GetMinConnections() < 0:
		return errors.New("PostgreSQL min connections must not be negative")
	case config.GetMinConnections() > config.GetMaxConnections():
		return errors.New("PostgreSQL min connections must not exceed max connections")
	case config.GetConnectionMaxLifetime().AsDuration() <= 0:
		return errors.New("PostgreSQL connection max lifetime must be positive")
	case config.GetConnectionMaxIdleTime().AsDuration() <= 0:
		return errors.New("PostgreSQL connection max idle time must be positive")
	default:
		return nil
	}
}
