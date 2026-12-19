// Package redis 构造原生 Redis 客户端，不负责业务访问或组件生命周期。
package redis

import (
	"crypto/tls"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	goredis "github.com/redis/go-redis/v9"
)

// Config 配置 Redis 客户端连接与连接池参数。
type Config struct {
	Addrs            []string      `json:"addrs,omitempty"`
	Username         string        `json:"username,omitempty"`
	Password         string        `json:"password,omitempty"`
	SentinelUsername string        `json:"sentinelUsername,omitempty"`
	SentinelPassword string        `json:"sentinelPassword,omitempty"`
	DB               int           `json:"db,omitempty"`
	MasterName       string        `json:"masterName,omitempty"`
	IsClusterMode    bool          `json:"isClusterMode,omitempty"`
	PoolSize         int           `json:"poolSize,omitempty"`
	MinIdleConns     int           `json:"minIdleConns,omitempty"`
	DialTimeout      time.Duration `json:"dialTimeout,omitempty"`
	ReadTimeout      time.Duration `json:"readTimeout,omitempty"`
	WriteTimeout     time.Duration `json:"writeTimeout,omitempty"`
	PoolTimeout      time.Duration `json:"poolTimeout,omitempty"`
	TLS              bool          `json:"tls,omitempty"`
	TLSServerName    string        `json:"tlsServerName,omitempty"`
}

// New 按原生 UniversalOptions 选择客户端；调用方负责启动探测和关闭。
// 本函数不执行 Ping，驱动仍可能按 MinIdleConns 配置后台建连。
func New(config Config) (goredis.UniversalClient, error) {
	if err := Validate(config); err != nil {
		return nil, fmt.Errorf("validate Redis config: %w", err)
	}

	return goredis.NewUniversalClient(buildOptions(config)), nil
}

// Validate 拒绝无效配置及会被原生工厂静默忽略的选项组合。
func Validate(config Config) error {
	if len(config.Addrs) == 0 {
		return errors.New("addresses are required")
	}

	for i, addr := range config.Addrs {
		if strings.TrimSpace(addr) == "" {
			return fmt.Errorf("address at index %d is empty", i)
		}
	}

	if config.DB < 0 {
		return errors.New("db must be non-negative")
	}

	if config.MasterName == "" && (len(config.Addrs) > 1 || config.IsClusterMode) && config.DB != 0 {
		return errors.New("cluster requires db 0")
	}

	if config.MasterName == "" && (config.SentinelUsername != "" || config.SentinelPassword != "") {
		return errors.New("sentinel credentials require master_name")
	}

	if config.PoolSize > 0 && config.MinIdleConns > config.PoolSize {
		return errors.New("redis min idle connections must not exceed pool size")
	}

	if config.PoolSize < 0 || config.MinIdleConns < 0 {
		return errors.New("pool sizes must be non-negative")
	}

	timeouts := []struct {
		name  string
		value time.Duration
	}{
		{name: "dial_timeout", value: config.DialTimeout},
		{name: "read_timeout", value: config.ReadTimeout},
		{name: "write_timeout", value: config.WriteTimeout},
		{name: "pool_timeout", value: config.PoolTimeout},
	}
	for _, timeout := range timeouts {
		if timeout.value < 0 {
			return fmt.Errorf("%s must be non-negative", timeout.name)
		}
	}

	if !config.TLS && config.TLSServerName != "" {
		return errors.New("tls_server_name requires tls")
	}

	return nil
}

func buildOptions(config Config) *goredis.UniversalOptions {
	options := &goredis.UniversalOptions{
		Addrs:                 slices.Clone(config.Addrs),
		Username:              config.Username,
		Password:              config.Password,
		SentinelUsername:      config.SentinelUsername,
		SentinelPassword:      config.SentinelPassword,
		DB:                    config.DB,
		MasterName:            config.MasterName,
		IsClusterMode:         config.IsClusterMode,
		PoolSize:              config.PoolSize,
		MinIdleConns:          config.MinIdleConns,
		DialTimeout:           config.DialTimeout,
		ReadTimeout:           config.ReadTimeout,
		WriteTimeout:          config.WriteTimeout,
		PoolTimeout:           config.PoolTimeout,
		ContextTimeoutEnabled: true,
	}
	if config.TLS {
		options.TLSConfig = &tls.Config{
			MinVersion: tls.VersionTLS12,
			ServerName: config.TLSServerName,
		}
	}

	return options
}
