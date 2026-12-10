package conf

import (
	"github.com/lgc202/ingate/internal/pkg/log"
	"github.com/lgc202/ingate/internal/pkg/mysql"
	"github.com/lgc202/ingate/internal/pkg/redis"
)

// ToLogConfig 转换普通运行日志配置。省略的 Log 使用基础包默认值。
func ToLogConfig(config *Log) log.Config {
	var outputs []log.Output
	for _, output := range config.GetOutputs() {
		outputs = append(outputs, log.Output(output))
	}

	file := config.GetFile()

	return log.Config{
		Level:     config.GetLevel(),
		Format:    log.Format(config.GetFormat()),
		Outputs:   outputs,
		AddSource: config.GetAddSource(),
		File: log.FileConfig{
			Path:       file.GetPath(),
			MaxSizeMB:  int(file.GetMaxSizeMb()),
			MaxBackups: int(file.GetMaxBackups()),
			MaxAgeDays: int(file.GetMaxAgeDays()),
			Compress:   file.GetCompress(),
		},
	}
}

// ToMySQLConfig 转换连接池配置。启动探测期限由组件持有。
func ToMySQLConfig(config *MySQL) mysql.Config {
	return mysql.Config{
		DSN:                   config.GetDsn(),
		MaxOpenConnections:    int(config.GetMaxOpenConnections()),
		MaxIdleConnections:    int(config.GetMaxIdleConnections()),
		ConnectionMaxLifetime: config.GetConnectionMaxLifetime().AsDuration(),
		ConnectionMaxIdleTime: config.GetConnectionMaxIdleTime().AsDuration(),
	}
}

// ToRedisConfig 转换客户端配置。地址由 Redis 客户端创建时复制。
func ToRedisConfig(config *Redis) redis.Config {
	return redis.Config{
		Addrs:            config.GetAddrs(),
		Username:         config.GetUsername(),
		Password:         config.GetPassword(),
		SentinelUsername: config.GetSentinelUsername(),
		SentinelPassword: config.GetSentinelPassword(),
		DB:               int(config.GetDb()),
		MasterName:       config.GetMasterName(),
		IsClusterMode:    config.GetIsClusterMode(),
		PoolSize:         int(config.GetPoolSize()),
		MinIdleConns:     int(config.GetMinIdleConns()),
		DialTimeout:      config.GetDialTimeout().AsDuration(),
		ReadTimeout:      config.GetReadTimeout().AsDuration(),
		WriteTimeout:     config.GetWriteTimeout().AsDuration(),
		PoolTimeout:      config.GetPoolTimeout().AsDuration(),
		TLS:              config.GetTls(),
		TLSServerName:    config.GetTlsServerName(),
	}
}
