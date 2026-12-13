// Package clickhouse 初始化 ClickHouse 原生连接，不承担业务表读写。
package clickhouse

import (
	"crypto/tls"
	"errors"
	"time"

	ch "github.com/ClickHouse/clickhouse-go/v2"
	"github.com/ClickHouse/clickhouse-go/v2/lib/driver"

	pkgconf "github.com/lgc202/ingate/internal/pkg/conf"
)

// Open 配置原生 ClickHouse 连接，调用方负责启动探测与关闭。
func Open(config *pkgconf.ClickHouse) (driver.Conn, error) {
	if len(config.GetAddresses()) == 0 {
		return nil, errors.New("ClickHouse addresses are required")
	}

	if config.GetDatabase() == "" {
		return nil, errors.New("ClickHouse database is required")
	}

	options := &ch.Options{
		Addr: config.GetAddresses(),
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

	return ch.Open(options)
}
