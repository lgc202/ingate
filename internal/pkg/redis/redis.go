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

	pkgconf "github.com/lgc202/ingate/internal/pkg/conf"
)

// New 按原生 UniversalOptions 选择客户端；调用方负责启动探测和关闭。
// 本函数不执行 Ping，驱动仍可能按 MinIdleConns 配置后台建连。
func New(config *pkgconf.Redis) (goredis.UniversalClient, error) {
	if err := Validate(config); err != nil {
		return nil, fmt.Errorf("validate Redis config: %w", err)
	}

	return goredis.NewUniversalClient(buildOptions(config)), nil
}

// Validate 拒绝无效配置及会被原生工厂静默忽略的选项组合。
func Validate(config *pkgconf.Redis) error {
	addrs := config.GetAddrs()
	if len(addrs) == 0 {
		return errors.New("addresses are required")
	}

	for i, addr := range addrs {
		if strings.TrimSpace(addr) == "" {
			return fmt.Errorf("address at index %d is empty", i)
		}
	}

	if config.GetDb() < 0 {
		return errors.New("db must be non-negative")
	}

	if config.GetMasterName() == "" && (len(addrs) > 1 || config.GetIsClusterMode()) && config.GetDb() != 0 {
		return errors.New("cluster requires db 0")
	}

	if config.GetMasterName() == "" && (config.GetSentinelUsername() != "" || config.GetSentinelPassword() != "") {
		return errors.New("sentinel credentials require master_name")
	}

	if config.GetPoolSize() > 0 && config.GetMinIdleConns() > config.GetPoolSize() {
		return errors.New("redis min idle connections must not exceed pool size")
	}

	if config.GetPoolSize() < 0 || config.GetMinIdleConns() < 0 {
		return errors.New("pool sizes must be non-negative")
	}

	timeouts := []struct {
		name  string
		value time.Duration
	}{
		{name: "dial_timeout", value: config.GetDialTimeout().AsDuration()},
		{name: "read_timeout", value: config.GetReadTimeout().AsDuration()},
		{name: "write_timeout", value: config.GetWriteTimeout().AsDuration()},
		{name: "pool_timeout", value: config.GetPoolTimeout().AsDuration()},
	}
	for _, timeout := range timeouts {
		if timeout.value < 0 {
			return fmt.Errorf("%s must be non-negative", timeout.name)
		}
	}

	if !config.GetTls() && config.GetTlsServerName() != "" {
		return errors.New("tls_server_name requires tls")
	}

	return nil
}

func buildOptions(config *pkgconf.Redis) *goredis.UniversalOptions {
	options := &goredis.UniversalOptions{
		Addrs:                 slices.Clone(config.GetAddrs()),
		Username:              config.GetUsername(),
		Password:              config.GetPassword(),
		SentinelUsername:      config.GetSentinelUsername(),
		SentinelPassword:      config.GetSentinelPassword(),
		DB:                    int(config.GetDb()),
		MasterName:            config.GetMasterName(),
		IsClusterMode:         config.GetIsClusterMode(),
		PoolSize:              int(config.GetPoolSize()),
		MinIdleConns:          int(config.GetMinIdleConns()),
		DialTimeout:           config.GetDialTimeout().AsDuration(),
		ReadTimeout:           config.GetReadTimeout().AsDuration(),
		WriteTimeout:          config.GetWriteTimeout().AsDuration(),
		PoolTimeout:           config.GetPoolTimeout().AsDuration(),
		ContextTimeoutEnabled: true,
	}
	if config.GetTls() {
		options.TLSConfig = &tls.Config{
			MinVersion: tls.VersionTLS12,
			ServerName: config.GetTlsServerName(),
		}
	}

	return options
}
