package clickhouse

import (
	"context"
	"embed"
	"errors"
	"fmt"
	"io/fs"

	"github.com/pressly/goose/v3"

	pkgconf "github.com/lgc202/ingate/internal/pkg/conf"
)

//go:embed migrations/*.sql
var embeddedMigrations embed.FS

// Migrate 将访问日志 ClickHouse Schema 迁移到最新版本。
func Migrate(ctx context.Context, config *pkgconf.ClickHouse) (err error) {
	sqlDB, err := OpenDB(config)
	if err != nil {
		return err
	}

	defer func() {
		if closeErr := sqlDB.Close(); closeErr != nil {
			err = errors.Join(err, fmt.Errorf("close ClickHouse: %w", closeErr))
		}
	}()

	migrationFS, err := fs.Sub(embeddedMigrations, "migrations")
	if err != nil {
		return fmt.Errorf("load migration files: %w", err)
	}

	provider, err := goose.NewProvider(
		goose.DialectClickHouse,
		sqlDB,
		migrationFS,
		goose.WithDisableGlobalRegistry(true),
		goose.WithLogger(goose.NopLogger()),
	)
	if err != nil {
		return fmt.Errorf("create migration provider: %w", err)
	}

	if err := provider.Ping(ctx); err != nil {
		return fmt.Errorf("ping ClickHouse: %w", err)
	}

	if _, err := provider.Up(ctx); err != nil {
		return fmt.Errorf("apply migrations: %w", err)
	}

	return nil
}
