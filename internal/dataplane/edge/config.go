package edge

import (
	"errors"
	"fmt"
	"net/netip"
	"os"
	"time"

	pkgconf "github.com/lgc202/ingate/internal/pkg/conf"
	"github.com/lgc202/ingate/internal/pkg/gateway"
)

// Config 描述 ingate-edge 边缘数据面进程的全部运行期配置。
type Config struct {
	Cluster       string             `json:"cluster,omitempty"`
	NodeID        string             `json:"nodeID,omitempty"`
	InstanceGroup string             `json:"instanceGroup,omitempty"`
	ControlPlane  ControlPlaneConfig `json:"controlPlane,omitempty"`
	Sockets       SocketsConfig      `json:"sockets,omitempty"`
	RateLimit     RateLimitConfig    `json:"rateLimit,omitempty"`
	Session       SessionConfig      `json:"session,omitempty"`
	ExtProc       ExtProcConfig      `json:"extProc,omitempty"`
	AccessLog     AccessLogConfig    `json:"accessLog,omitempty"`
	Discovery     DiscoveryConfig    `json:"discovery,omitempty"`
	Snapshot      SnapshotConfig     `json:"snapshot,omitempty"`
	Log           LogConfig          `json:"log,omitempty"`
}

// ControlPlaneConfig 配置连接控制面 Delta ADS 与双向心跳的地址与可选 mTLS 证书。
type ControlPlaneConfig struct {
	XDSAddress      string `json:"xdsAddress,omitempty"`
	CertificateFile string `json:"certificateFile,omitempty"`
	PrivateKeyFile  string `json:"privateKeyFile,omitempty"`
	CAFile          string `json:"caFile,omitempty"`
	ServerName      string `json:"serverName,omitempty"`
}

// SocketsConfig 配置 edge-sync.sock 与 edge-als.sock 路径及对端 UID 白名单。
type SocketsConfig struct {
	EdgeSyncSocket  string   `json:"edgeSyncSocket,omitempty"`
	EdgeALSSocket   string   `json:"edgeALSSocket,omitempty"`
	AllowedPeerUIDs []uint32 `json:"allowedPeerUIDs,omitempty"`
}

// RateLimitConfig 配置限流后端（memory / redis）及故障降级策略。
type RateLimitConfig struct {
	Driver       string `json:"driver,omitempty"`
	RedisAddr    string `json:"redisAddr,omitempty"`
	RedisPass    string `json:"redisPassword,omitempty"`
	FallbackMode string `json:"fallbackMode,omitempty"`
	MinNodes     int    `json:"minNodes,omitempty"`
}

// SessionConfig 配置不透明登录态会话映射后端（memory / redis + 本地只读热缓存）。
type SessionConfig struct {
	Driver      string `json:"driver,omitempty"`
	RedisAddr   string `json:"redisAddr,omitempty"`
	RedisPass   string `json:"redisPassword,omitempty"`
	MaxEntries  int    `json:"maxEntries,omitempty"`
	HotCacheTTL string `json:"hotCacheTTL,omitempty"`
}

// ExtProcConfig 配置 ext_proc 登录路由定向采样并发上限与内置签名安全插件参数。
type ExtProcConfig struct {
	MaxSamplingInflight int      `json:"maxSamplingInflight,omitempty"`
	BlockedIPs          []string `json:"blockedIPs,omitempty"`
}

// HotCacheTTLDuration 解析 Redis 会话存储本地只读热缓存过期时长。
func (c SessionConfig) HotCacheTTLDuration() time.Duration {
	d, err := time.ParseDuration(c.HotCacheTTL)
	if err != nil || d <= 0 {
		return 30 * time.Second
	}

	return d
}

// AccessLogConfig 配置访问日志聚批、本地 WAL 与下游 Sink（stdout / noop / clickhouse / kafka）。
type AccessLogConfig struct {
	Sink                string   `json:"sink,omitempty"`
	WALDir              string   `json:"walDir,omitempty"`
	BatchSize           int      `json:"batchSize,omitempty"`
	FlushInterval       string   `json:"flushInterval,omitempty"`
	ClickHouseAddresses []string `json:"clickhouseAddresses,omitempty"`
	ClickHouseDatabase  string   `json:"clickhouseDatabase,omitempty"`
	ClickHouseUsername  string   `json:"clickhouseUsername,omitempty"`
	ClickHousePassword  string   `json:"clickhousePassword,omitempty"`
	KafkaBrokers        []string `json:"kafkaBrokers,omitempty"`
	KafkaTopic          string   `json:"kafkaTopic,omitempty"`
}

// DiscoveryConfig 配置独立私网探测管理口与管理员显式放行的私网段白名单。
type DiscoveryConfig struct {
	Address             string   `json:"address,omitempty"`
	MaxInflight         int      `json:"maxInflight,omitempty"`
	AllowedPrivateCIDRs []string `json:"allowedPrivateCIDRs,omitempty"`
}

// SnapshotConfig 配置 EdgeSnapshot 可选磁盘缓存路径。
type SnapshotConfig struct {
	CachePath string `json:"cachePath,omitempty"`
}

// LogConfig 配置结构化日志级别与格式。
type LogConfig struct {
	Level  string `json:"level,omitempty"`
	Format string `json:"format,omitempty"`
}

// LoadConfig 读取并严格解析 ingate-edge YAML 配置。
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

// Validate 校验边缘数据面必需配置与私网 CIDR 语法。
func (c Config) Validate() error {
	if c.ControlPlane.XDSAddress == "" {
		return errors.New("controlPlane.xdsAddress is required")
	}

	if _, err := c.Discovery.ParseAllowedCIDRs(); err != nil {
		return err
	}

	return nil
}

// FlushIntervalDuration 解析访问日志刷盘间隔。
func (c AccessLogConfig) FlushIntervalDuration() time.Duration {
	d, err := time.ParseDuration(c.FlushInterval)
	if err != nil || d <= 0 {
		return 3 * time.Second
	}

	return d
}

// ParseAllowedCIDRs 解析管理员显式放行的探测私网段白名单。
func (c DiscoveryConfig) ParseAllowedCIDRs() ([]netip.Prefix, error) {
	out := make([]netip.Prefix, 0, len(c.AllowedPrivateCIDRs))
	for _, raw := range c.AllowedPrivateCIDRs {
		prefix, err := netip.ParsePrefix(raw)
		if err != nil {
			return nil, fmt.Errorf("invalid discovery.allowedPrivateCIDRs %q: %w", raw, err)
		}

		out = append(out, prefix)
	}

	return out, nil
}

func applyDefaults(cfg *Config) {
	cfg.Cluster = gateway.NormalizeCluster(cfg.Cluster)
	if cfg.NodeID == "" {
		host, _ := os.Hostname()
		if host == "" {
			host = "edge-local"
		}

		cfg.NodeID = host
	}

	if cfg.ControlPlane.XDSAddress == "" {
		cfg.ControlPlane.XDSAddress = "127.0.0.1:18000"
	}

	if cfg.Sockets.EdgeSyncSocket == "" {
		cfg.Sockets.EdgeSyncSocket = "/run/ingate/edge/edge-sync.sock"
	}

	if cfg.Sockets.EdgeALSSocket == "" {
		cfg.Sockets.EdgeALSSocket = "/run/ingate/edge/edge-als.sock"
	}

	if cfg.RateLimit.Driver == "" {
		cfg.RateLimit.Driver = "memory"
	}

	if cfg.RateLimit.FallbackMode == "" {
		cfg.RateLimit.FallbackMode = "bounded_local"
	}

	if cfg.RateLimit.MinNodes <= 0 {
		cfg.RateLimit.MinNodes = 1
	}

	if cfg.AccessLog.Sink == "" {
		cfg.AccessLog.Sink = "stdout"
	}

	if cfg.AccessLog.BatchSize <= 0 {
		cfg.AccessLog.BatchSize = 5000
	}

	if cfg.AccessLog.FlushInterval == "" {
		cfg.AccessLog.FlushInterval = "3s"
	}

	if cfg.Log.Level == "" {
		cfg.Log.Level = "info"
	}

	if cfg.Log.Format == "" {
		cfg.Log.Format = "json"
	}
}
