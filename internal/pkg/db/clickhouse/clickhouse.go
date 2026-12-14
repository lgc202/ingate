// Package clickhouse 提供 ClickHouse 原生连接初始化、Schema 迁移以及访问日志的写入与只读查询。
package clickhouse

import (
	"crypto/tls"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	ch "github.com/ClickHouse/clickhouse-go/v2"
	"github.com/ClickHouse/clickhouse-go/v2/lib/driver"

	pkgconf "github.com/lgc202/ingate/internal/pkg/conf"
)

// Open 配置原生 ClickHouse 连接，调用方负责启动探测与关闭。
func Open(config *pkgconf.ClickHouse) (driver.Conn, error) {
	options, err := buildOptions(config)
	if err != nil {
		return nil, err
	}

	return ch.Open(options)
}

// OpenDB 配置标准 database/sql ClickHouse 连接，供迁移工具使用。
func OpenDB(config *pkgconf.ClickHouse) (*sql.DB, error) {
	options, err := buildOptions(config)
	if err != nil {
		return nil, err
	}

	return ch.OpenDB(options), nil
}

func buildOptions(config *pkgconf.ClickHouse) (*ch.Options, error) {
	addresses := config.GetAddresses()
	if len(addresses) == 0 {
		return nil, errors.New("ClickHouse addresses are required")
	}

	for i, addr := range addresses {
		if strings.TrimSpace(addr) == "" {
			return nil, fmt.Errorf("ClickHouse address at index %d is empty", i)
		}
	}

	if strings.TrimSpace(config.GetDatabase()) == "" {
		return nil, errors.New("ClickHouse database is required")
	}

	options := &ch.Options{
		Addr: addresses,
		Auth: ch.Auth{
			Database: config.GetDatabase(),
			Username: config.GetUsername(),
			Password: config.GetPassword(),
		},
		DialTimeout: 5 * time.Second,
		ReadTimeout: 10 * time.Second,
	}
	if config.GetTls() {
		options.TLS = &tls.Config{MinVersion: tls.VersionTLS12}
	}

	return options, nil
}
