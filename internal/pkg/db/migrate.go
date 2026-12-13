// Package db 提供控制面 PostgreSQL 的 Schema 迁移、sqlc 生成查询及事务封装。
package db

import (
	"context"
	"embed"
	"errors"
	"fmt"
	"io/fs"

	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"

	"github.com/lgc202/ingate/internal/pkg/postgres"
)

//go:embed migrations/*.sql
var embeddedMigrations embed.FS

// Migrate 将控制面 PostgreSQL Schema 迁移到最新版本。
func Migrate(ctx context.Context, dsn string) (err error) {
	connConfig, err := postgres.ParseConfig(dsn)
	if err != nil {
		return err
	}

	migrationFS, err := fs.Sub(embeddedMigrations, "migrations")
	if err != nil {
		return fmt.Errorf("load migration files: %w", err)
	}

	sqlDB := stdlib.OpenDB(*connConfig)
	defer func() {
		if closeErr := sqlDB.Close(); closeErr != nil {
			err = errors.Join(err, fmt.Errorf("close PostgreSQL: %w", closeErr))
		}
	}()

	provider, err := goose.NewProvider(
		goose.DialectPostgres,
		sqlDB,
		migrationFS,
		goose.WithDisableGlobalRegistry(true),
		goose.WithLogger(goose.NopLogger()),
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
