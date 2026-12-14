package adminapi

import (
	"context"
	"fmt"

	"github.com/lgc202/ingate/internal/adminapi/conf"
	pkgconf "github.com/lgc202/ingate/internal/pkg/conf"
	"github.com/lgc202/ingate/internal/pkg/db/postgres"
)

// Migrate 将 Admin API 的 PostgreSQL Schema 迁移到当前版本。
func Migrate(ctx context.Context, configFile string) error {
	config := new(conf.Bootstrap)
	if err := pkgconf.DecodeYAMLProto(configFile, config); err != nil {
		return fmt.Errorf("load Admin API config: %w", err)
	}

	dsn := config.GetPostgres().GetDsn()
	if dsn == "" {
		return fmt.Errorf("load Admin API config %q: postgres.dsn is required", configFile)
	}

	if err := postgres.Migrate(ctx, dsn); err != nil {
		return fmt.Errorf("migrate Admin API database: %w", err)
	}

	return nil
}
