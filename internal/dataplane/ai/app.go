package ai

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"

	"github.com/lgc202/ingate/internal/dataplane/ai/bridge"
	"github.com/lgc202/ingate/internal/dataplane/ai/egress"
	"github.com/lgc202/ingate/internal/dataplane/ai/mcp"
	"github.com/lgc202/ingate/internal/dataplane/ai/model"
	"github.com/lgc202/ingate/internal/dataplane/snapshot"
	"github.com/lgc202/ingate/internal/pkg/crypto"
	"github.com/lgc202/ingate/internal/pkg/gateway"
	"github.com/lgc202/ingate/internal/pkg/serve"
)

// Run 装配并运行 ingate-ai 全部核心 Runner（AISnapshot、policy/als UDS 桥接与 ai.sock HTTP/H2C 服务）。
// 进程级零数据库/Redis/ClickHouse/Kafka 驱动链接，所有限流与日志经 UDS gRPC 交由 ingate-edge。
func Run(ctx context.Context, cfg Config, logger *slog.Logger) (retErr error) {
	if logger == nil {
		logger = slog.Default()
	}

	if err := cfg.Validate(); err != nil {
		return err
	}

	var closers []func() error
	defer func() {
		for i := len(closers) - 1; i >= 0; i-- {
			retErr = errors.Join(retErr, closers[i]())
		}
	}()

	keySet, err := loadSnapshotKeySet(cfg.Snapshot)
	if err != nil {
		return err
	}

	aiSnap, xdsConn, err := snapshot.Dial(snapshot.ClientOptions{
		Address:       cfg.ControlPlane.XDSAddress,
		NodeID:        cfg.NodeID,
		InstanceGroup: cfg.InstanceGroup,
		TypeURL:       gateway.AIResourceType,
		TLS:           toSnapshotTLS(cfg.ControlPlane),
		CachePath:     cfg.Snapshot.CachePath,
		CacheKeySet:   keySet,
		Logger:        logger,
	})
	if err != nil {
		return err
	}

	closers = append(closers, xdsConn.Close)

	policyBridge, policyConn, err := bridge.DialPolicy(cfg.Sockets.EdgeSyncSocket, cfg.Policy.TimeoutDuration(), logger)
	if err != nil {
		return err
	}

	closers = append(closers, policyConn.Close)

	logBridge, alsConn, err := bridge.DialLogs(cfg.Sockets.EdgeALSSocket, logger)
	if err != nil {
		return err
	}

	closers = append(closers, alsConn.Close)

	egressClient := egress.NewClient(cfg.Sockets.AIEgressSocket)
	closers = append(closers, func() error {
		egressClient.CloseIdleConnections()
		return nil
	})

	var directPool *egress.ManagedPool
	if cfg.DirectEgress.Enabled {
		directPool = egress.NewManagedPool(egress.DirectPoolConfig{
			Enabled:          true,
			AllowedHosts:     cfg.DirectEgress.AllowedHosts,
			MaxConnsPerHost:  cfg.DirectEgress.MaxConnsPerHost,
			FailureThreshold: cfg.DirectEgress.FailureThreshold,
			CircuitCooldown:  cfg.DirectEgress.CircuitCooldownDuration(),
		})
		closers = append(closers, func() error {
			directPool.CloseIdleConnections()
			return nil
		})
		logger.InfoContext(ctx, "managed provider direct egress pool enabled", "allowed_hosts", cfg.DirectEgress.AllowedHosts)
	}

	modelProxy := model.New(model.Options{
		XDS:          aiSnap,
		Client:       egressClient,
		DirectPool:   directPool,
		MaxBodyBytes: 8 << 20,
		Logger:       logger,
		Reporter:     logBridge,
		RateLimiter:  policyBridge,
	})
	mcpProxy := mcp.New(mcp.Options{
		XDS:          aiSnap,
		Client:       egressClient,
		MaxBodyBytes: 4 << 20,
		Logger:       logger,
		Reporter:     logBridge,
		RateLimiter:  policyBridge,
	})

	aiSrv, err := NewServer(ServerOptions{
		SocketPath:      cfg.Sockets.AISocket,
		AllowedPeerUIDs: cfg.Sockets.AllowedPeerUIDs,
		ModelProxy:      modelProxy,
		MCPProxy:        mcpProxy,
		Logger:          logger,
	})
	if err != nil {
		return err
	}

	return serve.Run(ctx, aiSnap, policyBridge, logBridge, aiSrv)
}

func loadSnapshotKeySet(cfg SnapshotConfig) (*crypto.KeySet, error) {
	if len(cfg.KeysBase64) == 0 {
		return nil, nil
	}

	keys := make(map[string][]byte, len(cfg.KeysBase64))
	for id, encoded := range cfg.KeysBase64 {
		raw, err := base64.StdEncoding.DecodeString(encoded)
		if err != nil {
			return nil, fmt.Errorf("decode snapshot KEK %q: %w", id, err)
		}

		keys[id] = raw
	}

	return crypto.NewKeySet(cfg.ActiveKeyID, keys)
}

func toSnapshotTLS(cfg ControlPlaneConfig) *snapshot.TLSConfig {
	if cfg.CertificateFile == "" {
		return nil
	}

	return &snapshot.TLSConfig{
		CertificateFile: cfg.CertificateFile,
		PrivateKeyFile:  cfg.PrivateKeyFile,
		CAFile:          cfg.CAFile,
		ServerName:      cfg.ServerName,
	}
}
