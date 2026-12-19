// Package postgres 提供控制面 PostgreSQL 的连接池初始化、Schema 迁移、事务与查询辅助。
package postgres

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Config 配置 PostgreSQL 连接池参数。
type Config struct {
	DSN                   string        `json:"dsn,omitempty"`
	MaxConnections        int32         `json:"maxConnections,omitempty"`
	MinConnections        int32         `json:"minConnections,omitempty"`
	ConnectionMaxLifetime time.Duration `json:"connectionMaxLifetime,omitempty"`
	ConnectionMaxIdleTime time.Duration `json:"connectionMaxIdleTime,omitempty"`
}

// OpenOption 自定义 PostgreSQL 连接池附加参数。
type OpenOption func(*pgxpool.Config)

// WithIdleInTransactionTimeout 设置会话级 idle_in_transaction_session_timeout，防止长事务钉住 xmin。
func WithIdleInTransactionTimeout(timeout time.Duration) OpenOption {
	return func(cfg *pgxpool.Config) {
		if timeout <= 0 {
			return
		}

		if cfg.ConnConfig.RuntimeParams == nil {
			cfg.ConnConfig.RuntimeParams = make(map[string]string)
		}

		cfg.ConnConfig.RuntimeParams["idle_in_transaction_session_timeout"] = strconv.FormatInt(timeout.Milliseconds(), 10)
	}
}

// Open 配置 PostgreSQL 原生连接池，但不执行网络探测或数据库迁移。
// 调用方负责使用带超时的 Context 调用 Ping 验证可用性，并在停止时调用 Close。
func Open(ctx context.Context, config Config, opts ...OpenOption) (*pgxpool.Pool, error) {
	if err := validateConfig(config); err != nil {
		return nil, err
	}

	poolConfig, err := pgxpool.ParseConfig(config.DSN)
	if err != nil {
		return nil, fmt.Errorf("parse PostgreSQL DSN: %w", err)
	}

	poolConfig.MaxConns = config.MaxConnections
	poolConfig.MinConns = config.MinConnections
	poolConfig.MaxConnLifetime = config.ConnectionMaxLifetime
	poolConfig.MaxConnIdleTime = config.ConnectionMaxIdleTime
	for _, opt := range opts {
		if opt != nil {
			opt(poolConfig)
		}
	}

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

func validateConfig(config Config) error {
	switch {
	case config.DSN == "":
		return errors.New("PostgreSQL DSN is required")
	case config.MaxConnections <= 0:
		return errors.New("PostgreSQL max connections must be positive")
	case config.MinConnections < 0:
		return errors.New("PostgreSQL min connections must not be negative")
	case config.MinConnections > config.MaxConnections:
		return errors.New("PostgreSQL min connections must not exceed max connections")
	case config.ConnectionMaxLifetime <= 0:
		return errors.New("PostgreSQL connection max lifetime must be positive")
	case config.ConnectionMaxIdleTime <= 0:
		return errors.New("PostgreSQL connection max idle time must be positive")
	default:
		return nil
	}
}
