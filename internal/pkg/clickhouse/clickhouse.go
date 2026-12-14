// Package clickhouse 初始化 ClickHouse 原生连接，不承担业务表读写。
package clickhouse

import (
	"crypto/tls"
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
