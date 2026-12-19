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
)

// Config 配置原生 ClickHouse 连接参数。
type Config struct {
	Addresses []string `json:"addresses,omitempty"`
	Database  string   `json:"database,omitempty"`
	Username  string   `json:"username,omitempty"`
	Password  string   `json:"password,omitempty"`
	TLS       bool     `json:"tls,omitempty"`
}

// Open 配置原生 ClickHouse 连接，调用方负责启动探测与关闭。
func Open(config Config) (driver.Conn, error) {
	options, err := buildOptions(config)
	if err != nil {
		return nil, err
	}

	return ch.Open(options)
}

// OpenDB 配置标准 database/sql ClickHouse 连接，供迁移工具使用。
func OpenDB(config Config) (*sql.DB, error) {
	options, err := buildOptions(config)
	if err != nil {
		return nil, err
	}

	return ch.OpenDB(options), nil
}

func buildOptions(config Config) (*ch.Options, error) {
	if len(config.Addresses) == 0 {
		return nil, errors.New("ClickHouse addresses are required")
	}

	for i, addr := range config.Addresses {
		if strings.TrimSpace(addr) == "" {
			return nil, fmt.Errorf("ClickHouse address at index %d is empty", i)
		}
	}

	if strings.TrimSpace(config.Database) == "" {
		return nil, errors.New("ClickHouse database is required")
	}

	options := &ch.Options{
		Addr: config.Addresses,
		Auth: ch.Auth{
			Database: config.Database,
			Username: config.Username,
			Password: config.Password,
		},
		DialTimeout: 5 * time.Second,
		ReadTimeout: 10 * time.Second,
	}
	if config.TLS {
		options.TLS = &tls.Config{MinVersion: tls.VersionTLS12}
	}

	return options, nil
}
