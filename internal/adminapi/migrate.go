package adminapi

import (
	"context"
	"fmt"

	"github.com/lgc202/ingate/internal/adminapi/conf"
	"github.com/lgc202/ingate/internal/adminapi/migration"
	pkgconf "github.com/lgc202/ingate/internal/pkg/conf"
)

// Migrate 将 Admin API 的 MySQL Schema 迁移到当前版本。
func Migrate(ctx context.Context, configFile string) error {
	config := new(conf.Bootstrap)
	if err := pkgconf.DecodeYAMLProto(configFile, config); err != nil {
		return fmt.Errorf("load Admin API config: %w", err)
	}

	dsn := config.GetMysql().GetDsn()
	if dsn == "" {
		return fmt.Errorf("load Admin API config %q: mysql.dsn is required", configFile)
	}

	if err := migration.Up(ctx, dsn); err != nil {
		return fmt.Errorf("migrate Admin API database: %w", err)
	}

	return nil
}
