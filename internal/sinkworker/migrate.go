package sinkworker

import (
	"context"
	"fmt"

	pkgconf "github.com/lgc202/ingate/internal/pkg/conf"
	"github.com/lgc202/ingate/internal/pkg/db/clickhouse"
	"github.com/lgc202/ingate/internal/sinkworker/conf"
)

// Migrate 将访问日志 ClickHouse Schema 迁移到当前版本。
func Migrate(ctx context.Context, configFile string) error {
	config := new(conf.Bootstrap)
	if err := pkgconf.DecodeYAMLProto(configFile, config); err != nil {
		return fmt.Errorf("load sink worker config: %w", err)
	}

	if err := clickhouse.Migrate(ctx, config.GetClickhouse()); err != nil {
		return fmt.Errorf("migrate ClickHouse database: %w", err)
	}

	return nil
}
