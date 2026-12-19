package controlplane

import (
	"errors"
	"time"

	pkgconf "github.com/lgc202/ingate/internal/pkg/conf"
	"github.com/lgc202/ingate/internal/pkg/gateway"
)

// Config 描述 ingate-control-plane 的全部运行期配置。
type Config struct {
	Cluster    string           `json:"cluster,omitempty"`
	HTTP       HTTPConfig       `json:"http,omitempty"`
	XDS        XDSConfig        `json:"xds,omitempty"`
	Database   DatabaseConfig   `json:"database,omitempty"`
	Notifier   NotifierConfig   `json:"notifier,omitempty"`
	ClickHouse ClickHouseConfig `json:"clickhouse,omitempty"`
	Dataplane  DataplaneConfig  `json:"dataplane,omitempty"`
	Crypto     CryptoConfig     `json:"crypto,omitempty"`
	Analyzer   AnalyzerConfig   `json:"analyzer,omitempty"`
	Discovery  DiscoveryConfig  `json:"discovery,omitempty"`
	Log        LogConfig        `json:"log,omitempty"`
}

// HTTPConfig 配置 Admin API 与静态 Console 监听参数。
type HTTPConfig struct {
	Address        string `json:"address,omitempty"`
	ConsoleDir     string `json:"consoleDir,omitempty"`
	RequestTimeout string `json:"requestTimeout,omitempty"`
}

// XDSConfig 配置 Delta ADS 与双向心跳 gRPC 监听及可选 mTLS 证书。
type XDSConfig struct {
	Address         string            `json:"address,omitempty"`
	CertificateFile string            `json:"certificateFile,omitempty"`
	PrivateKeyFile  string            `json:"privateKeyFile,omitempty"`
	ClientCAFile    string            `json:"clientCAFile,omitempty"`
	Clients         map[string]string `json:"clients,omitempty"`
	AllowInsecureAI bool              `json:"allowInsecureAI,omitempty"`
}

// DatabaseConfig 配置控制面 PostgreSQL 双域隔离 DSN（单机可指向同库，默认独立迁移版本表）。
type DatabaseConfig struct {
	ConfigDSN               string `json:"configDSN,omitempty"`
	OpsDSN                  string `json:"opsDSN,omitempty"`
	MaxConnections          int32  `json:"maxConnections,omitempty"`
	MinConnections          int32  `json:"minConnections,omitempty"`
	IdleInTransactionMillis int64  `json:"idleInTransactionMillis,omitempty"`
}

// NotifierConfig 配置跨副本配置变更唤醒机制（memory / pg / redis）。
type NotifierConfig struct {
	Driver    string `json:"driver,omitempty"`
	Channel   string `json:"channel,omitempty"`
	RedisAddr string `json:"redisAddr,omitempty"`
	RedisPass string `json:"redisPassword,omitempty"`
}

// ClickHouseConfig 配置可选的只读可观测查询库。
type ClickHouseConfig struct {
	Addresses []string `json:"addresses,omitempty"`
	Database  string   `json:"database,omitempty"`
	Username  string   `json:"username,omitempty"`
	Password  string   `json:"password,omitempty"`
}

// DataplaneConfig 配置数据面本机 UDS 路径，供 xDS 编译器生成 Envoy 内部 Cluster 与 Listener。
type DataplaneConfig struct {
	EdgeSyncSocket string `json:"edgeSyncSocket,omitempty"`
	EdgeALSSocket  string `json:"edgeALSSocket,omitempty"`
	AISocket       string `json:"aiSocket,omitempty"`
	AIEgressSocket string `json:"aiEgressSocket,omitempty"`
	SystemCABundle string `json:"systemCABundle,omitempty"`
}

// CryptoConfig 配置 configstore Secret 静态加密的多版本 KEK 与可选 KMS/Vault 密钥文件热轮换。
type CryptoConfig struct {
	ActiveKeyID    string            `json:"activeKeyID,omitempty"`
	KeysBase64     map[string]string `json:"keysBase64,omitempty"`
	KeyFile        string            `json:"keyFile,omitempty"`
	ReloadInterval string            `json:"reloadInterval,omitempty"`
}

// AnalyzerConfig 配置控制面异步 API 资产与账号分析器的事件来源与有界聚簇参数。
type AnalyzerConfig struct {
	Source       string   `json:"source,omitempty"`
	PollInterval string   `json:"pollInterval,omitempty"`
	MaxPathSlots int      `json:"maxPathSlots,omitempty"`
	Namespaces   []string `json:"namespaces,omitempty"`
	KafkaBrokers []string `json:"kafkaBrokers,omitempty"`
	KafkaGroup   string   `json:"kafkaGroup,omitempty"`
	KafkaTopic   string   `json:"kafkaTopic,omitempty"`
}

// DiscoveryConfig 配置数据面边缘节点私网探测管理口地址。
type DiscoveryConfig struct {
	EdgeAddress string `json:"edgeAddress,omitempty"`
}

// LogConfig 配置结构化日志级别与格式。
type LogConfig struct {
	Level  string `json:"level,omitempty"`
	Format string `json:"format,omitempty"`
}

// LoadConfig 读取并严格解析控制面 YAML 启动配置，自动应用合理缺省值。
func LoadConfig(path string) (Config, error) {
	var cfg Config
	if path != "" {
		if err := pkgconf.LoadYAMLFile(path, &cfg); err != nil {
			return Config{}, err
		}
	}

	applyDefaults(&cfg)

	return cfg, nil
}

// Validate 校验指定运行模式下的必需配置项。
func (c Config) Validate(dbLess bool) error {
	if !dbLess && c.Database.ConfigDSN == "" {
		return errors.New("database.configDSN is required unless --config-file DB-less mode is enabled")
	}

	return nil
}

// RequestTimeoutDuration 返回解析后的单请求超时时长。
func (c HTTPConfig) RequestTimeoutDuration() time.Duration {
	d, err := time.ParseDuration(c.RequestTimeout)
	if err != nil || d <= 0 {
		return 15 * time.Second
	}

	return d
}

// ReloadIntervalDuration 返回解析后的 KEK 热轮换检查周期。
func (c CryptoConfig) ReloadIntervalDuration() time.Duration {
	d, err := time.ParseDuration(c.ReloadInterval)
	if err != nil || d <= 0 {
		return 30 * time.Second
	}

	return d
}

// PollIntervalDuration 返回解析后的分析器微批周期。
func (c AnalyzerConfig) PollIntervalDuration() time.Duration {
	d, err := time.ParseDuration(c.PollInterval)
	if err != nil || d <= 0 {
		return 30 * time.Second
	}

	return d
}

func applyDefaults(cfg *Config) {
	cfg.Cluster = gateway.NormalizeCluster(cfg.Cluster)
	if cfg.HTTP.Address == "" {
		cfg.HTTP.Address = ":8081"
	}

	if cfg.HTTP.RequestTimeout == "" {
		cfg.HTTP.RequestTimeout = "15s"
	}

	if cfg.XDS.Address == "" {
		cfg.XDS.Address = ":18000"
	}

	if cfg.Database.OpsDSN == "" {
		cfg.Database.OpsDSN = cfg.Database.ConfigDSN
	}

	if cfg.Database.MaxConnections <= 0 {
		cfg.Database.MaxConnections = 20
	}

	if cfg.Database.MinConnections <= 0 {
		cfg.Database.MinConnections = 2
	}

	if cfg.Database.IdleInTransactionMillis <= 0 {
		cfg.Database.IdleInTransactionMillis = 5000
	}

	if cfg.Notifier.Driver == "" {
		cfg.Notifier.Driver = "memory"
	}

	if cfg.Notifier.Channel == "" {
		cfg.Notifier.Channel = "ingate_config_changed"
	}

	if cfg.Dataplane.EdgeSyncSocket == "" {
		cfg.Dataplane.EdgeSyncSocket = "/run/ingate/edge/edge-sync.sock"
	}

	if cfg.Dataplane.EdgeALSSocket == "" {
		cfg.Dataplane.EdgeALSSocket = "/run/ingate/edge/edge-als.sock"
	}

	if cfg.Dataplane.AISocket == "" {
		cfg.Dataplane.AISocket = "/run/ingate/ai/ai.sock"
	}

	if cfg.Dataplane.AIEgressSocket == "" {
		cfg.Dataplane.AIEgressSocket = "/run/ingate/egress/egress.sock"
	}

	if cfg.Log.Level == "" {
		cfg.Log.Level = "info"
	}

	if cfg.Log.Format == "" {
		cfg.Log.Format = "json"
	}
}
