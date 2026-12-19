package postgres

import (
	"context"
	"errors"
	"fmt"
	"io/fs"

	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
)

// MigrateFS 使用调用方提供的嵌入迁移目录与独立版本表名执行 PostgreSQL 迁移。
// tableName 为空时使用 goose 默认表名；双域共库部署时须为不同存储域传入独立版本表名。
func MigrateFS(ctx context.Context, dsn string, migrationFS fs.FS, tableName string) (err error) {
	connConfig, err := ParseConfig(dsn)
	if err != nil {
		return err
	}

	sqlDB := stdlib.OpenDB(*connConfig)
	defer func() {
		if closeErr := sqlDB.Close(); closeErr != nil {
			err = errors.Join(err, fmt.Errorf("close PostgreSQL: %w", closeErr))
		}
	}()

	opts := []goose.ProviderOption{
		goose.WithDisableGlobalRegistry(true),
		goose.WithLogger(goose.NopLogger()),
	}
	if tableName != "" {
		opts = append(opts, goose.WithTableName(tableName))
	}

	provider, err := goose.NewProvider(
		goose.DialectPostgres,
		sqlDB,
		migrationFS,
		opts...,
	)
	if err != nil {
		return fmt.Errorf("create migration provider: %w", err)
	}

	if err := provider.Ping(ctx); err != nil {
		return fmt.Errorf("ping PostgreSQL: %w", err)
	}

	if _, err := provider.Up(ctx); err != nil {
		return fmt.Errorf("apply migrations: %w", err)
	}

	return nil
}
