package ai

import (
	"errors"
	"os"
	"time"

	pkgconf "github.com/lgc202/ingate/internal/pkg/conf"
)

// Config 描述 ingate-ai 推理代理进程的全部运行期配置（零数据库、零 Redis、零 Kafka 配置）。
type Config struct {
	NodeID        string             `json:"nodeID,omitempty"`
	InstanceGroup string             `json:"instanceGroup,omitempty"`
	ControlPlane  ControlPlaneConfig `json:"controlPlane,omitempty"`
	Sockets       SocketsConfig      `json:"sockets,omitempty"`
	DirectEgress  DirectEgressConfig `json:"directEgress,omitempty"`
	Policy        PolicyBridgeConfig `json:"policy,omitempty"`
	Snapshot      SnapshotConfig     `json:"snapshot,omitempty"`
	Log           LogConfig          `json:"log,omitempty"`
}

// ControlPlaneConfig 配置连接控制面 Delta ADS（AISnapshot）的地址与可选 mTLS 证书。
type ControlPlaneConfig struct {
	XDSAddress      string `json:"xdsAddress,omitempty"`
	CertificateFile string `json:"certificateFile,omitempty"`
	PrivateKeyFile  string `json:"privateKeyFile,omitempty"`
	CAFile          string `json:"caFile,omitempty"`
	ServerName      string `json:"serverName,omitempty"`
}

// SocketsConfig 配置 ai.sock 监听路径、回 Envoy 的 egress.sock 与连接 edge 的 UDS 路径。
type SocketsConfig struct {
	AISocket        string   `json:"aiSocket,omitempty"`
	AIEgressSocket  string   `json:"aiEgressSocket,omitempty"`
	EdgeSyncSocket  string   `json:"edgeSyncSocket,omitempty"`
	EdgeALSSocket   string   `json:"edgeALSSocket,omitempty"`
	AllowedPeerUIDs []uint32 `json:"allowedPeerUIDs,omitempty"`
}

// DirectEgressConfig 配置可选的受管公有大模型提供商直连出向池（默认关闭）。
type DirectEgressConfig struct {
	Enabled          bool     `json:"enabled,omitempty"`
	AllowedHosts     []string `json:"allowedHosts,omitempty"`
	MaxConnsPerHost  int      `json:"maxConnsPerHost,omitempty"`
	FailureThreshold int      `json:"failureThreshold,omitempty"`
	CircuitCooldown  string   `json:"circuitCooldown,omitempty"`
}

// CircuitCooldownDuration 解析直连熔断冷却时间。
func (c DirectEgressConfig) CircuitCooldownDuration() time.Duration {
	d, err := time.ParseDuration(c.CircuitCooldown)
	if err != nil || d <= 0 {
		return 30 * time.Second
	}

	return d
}

// PolicyBridgeConfig 配置调用 edge-sync.sock 限流桥接的超时。
type PolicyBridgeConfig struct {
	Timeout string `json:"timeout,omitempty"`
}

// SnapshotConfig 配置 AISnapshot 的可选 KEK 加密落盘（默认 memory-only，未配 KEK 严禁落盘）。
type SnapshotConfig struct {
	CachePath   string            `json:"cachePath,omitempty"`
	ActiveKeyID string            `json:"activeKeyID,omitempty"`
	KeysBase64  map[string]string `json:"keysBase64,omitempty"`
}

// LogConfig 配置结构化日志级别与格式。
type LogConfig struct {
	Level  string `json:"level,omitempty"`
	Format string `json:"format,omitempty"`
}

// LoadConfig 读取并严格解析 ingate-ai YAML 配置。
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

// Validate 校验 AI 数据面必需配置。
func (c Config) Validate() error {
	if c.ControlPlane.XDSAddress == "" {
		return errors.New("controlPlane.xdsAddress is required")
	}

	return nil
}

// TimeoutDuration 解析策略桥接单次调用超时。
func (c PolicyBridgeConfig) TimeoutDuration() time.Duration {
	d, err := time.ParseDuration(c.Timeout)
	if err != nil || d <= 0 {
		return 50 * time.Millisecond
	}

	return d
}

func applyDefaults(cfg *Config) {
	if cfg.NodeID == "" {
		host, _ := os.Hostname()
		if host == "" {
			host = "ai-local"
		}

		cfg.NodeID = host
	}

	if cfg.ControlPlane.XDSAddress == "" {
		cfg.ControlPlane.XDSAddress = "127.0.0.1:18000"
	}

	if cfg.Sockets.AISocket == "" {
		cfg.Sockets.AISocket = "/run/ingate/ai/ai.sock"
	}

	if cfg.Sockets.AIEgressSocket == "" {
		cfg.Sockets.AIEgressSocket = "/run/ingate/egress/egress.sock"
	}

	if cfg.Sockets.EdgeSyncSocket == "" {
		cfg.Sockets.EdgeSyncSocket = "/run/ingate/edge/edge-sync.sock"
	}

	if cfg.Sockets.EdgeALSSocket == "" {
		cfg.Sockets.EdgeALSSocket = "/run/ingate/edge/edge-als.sock"
	}

	if cfg.Policy.Timeout == "" {
		cfg.Policy.Timeout = "50ms"
	}

	if cfg.Log.Level == "" {
		cfg.Log.Level = "info"
	}

	if cfg.Log.Format == "" {
		cfg.Log.Format = "json"
	}
}
