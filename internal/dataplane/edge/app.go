package edge

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"time"

	"github.com/twmb/franz-go/pkg/kgo"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"

	"github.com/lgc202/ingate/internal/dataplane/edge/als"
	"github.com/lgc202/ingate/internal/dataplane/edge/discovery"
	"github.com/lgc202/ingate/internal/dataplane/edge/extproc"
	"github.com/lgc202/ingate/internal/dataplane/edge/policy"
	"github.com/lgc202/ingate/internal/dataplane/snapshot"
	"github.com/lgc202/ingate/internal/pkg/accesslog"
	accesslogch "github.com/lgc202/ingate/internal/pkg/accesslog/clickhouse"
	accesslogkafka "github.com/lgc202/ingate/internal/pkg/accesslog/kafka"
	accesslogstdout "github.com/lgc202/ingate/internal/pkg/accesslog/stdout"
	chdb "github.com/lgc202/ingate/internal/pkg/db/clickhouse"
	"github.com/lgc202/ingate/internal/pkg/gateway"
	"github.com/lgc202/ingate/internal/pkg/ratelimit"
	rlmem "github.com/lgc202/ingate/internal/pkg/ratelimit/memory"
	rlredis "github.com/lgc202/ingate/internal/pkg/ratelimit/redis"
	pkgredis "github.com/lgc202/ingate/internal/pkg/redis"
	controlv1 "github.com/lgc202/ingate/internal/pkg/rpc/gen/control/v1"
	"github.com/lgc202/ingate/internal/pkg/serve"
	"github.com/lgc202/ingate/internal/pkg/session"
	sessionmem "github.com/lgc202/ingate/internal/pkg/session/memory"
	sessionredis "github.com/lgc202/ingate/internal/pkg/session/redis"
)

// Run 装配并运行 ingate-edge 全部核心 Runner（EdgeSnapshot、心跳、edge-sync、edge-als 与可选私网探测）。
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

	edgeSnap, xdsConn, err := snapshot.Dial(snapshot.ClientOptions{
		Address:       cfg.ControlPlane.XDSAddress,
		NodeID:        cfg.NodeID,
		InstanceGroup: cfg.InstanceGroup,
		TypeURL:       gateway.EdgeResourceType,
		TLS:           toSnapshotTLS(cfg.ControlPlane),
		CachePath:     cfg.Snapshot.CachePath,
		Logger:        logger,
	})
	if err != nil {
		return err
	}

	closers = append(closers, xdsConn.Close)

	ctrlConn, err := grpc.NewClient(cfg.ControlPlane.XDSAddress, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		return fmt.Errorf("dial control plane heartbeat: %w", err)
	}

	closers = append(closers, ctrlConn.Close)

	var policySvc *policy.Service
	hb := NewHeartbeatRunner(HeartbeatOptions{
		Client:            controlv1.NewControlServiceClient(ctrlConn),
		Cluster:           cfg.Cluster,
		NodeID:            cfg.NodeID,
		Role:              "edge",
		MinNodes:          cfg.RateLimit.MinNodes,
		AppliedRevisionFn: edgeSnap.AppliedRevision,
		LastNACKFn:        edgeSnap.LastNACKReason,
		DegradedFn: func() bool {
			return policySvc != nil && policySvc.Degraded()
		},
		Logger: logger,
	})

	limiter, rlClosers, err := buildRateLimiter(cfg.RateLimit, hb.ActiveEdgeCount, logger)
	if err != nil {
		return err
	}

	closers = append(closers, rlClosers...)

	policySvc, err = policy.NewService(limiter, policy.WithSnapshots(edgeSnap))
	if err != nil {
		return err
	}

	sessionStore, sessClosers, err := buildSessionStore(cfg.Session)
	if err != nil {
		return err
	}

	closers = append(closers, sessClosers...)

	extProcOpts := []extproc.Option{
		extproc.WithSessionStore(sessionStore),
		extproc.WithMaxSamplingInflight(cfg.ExtProc.MaxSamplingInflight),
		extproc.WithLogger(logger),
	}
	if len(cfg.ExtProc.BlockedIPs) > 0 {
		extProcOpts = append(extProcOpts, extproc.WithPluginRegistry(
			extproc.NewRegistry(extproc.NewIPBlocklistPlugin(cfg.ExtProc.BlockedIPs)),
		))
	}

	extProcSrv := extproc.NewServer(edgeSnap, policySvc, extProcOpts...)
	syncSrv, err := NewSyncServer(SyncServerOptions{
		SocketPath:      cfg.Sockets.EdgeSyncSocket,
		AllowedPeerUIDs: cfg.Sockets.AllowedPeerUIDs,
		Policy:          policySvc,
		ExtProc:         extProcSrv,
		Logger:          logger,
	})
	if err != nil {
		return err
	}

	sink, sinkClosers, err := buildAccessLogSink(cfg.AccessLog)
	if err != nil {
		return err
	}

	closers = append(closers, sinkClosers...)

	alsReceiver, err := als.NewReceiver(als.Options{
		Sink:          sink,
		BatchSize:     cfg.AccessLog.BatchSize,
		FlushInterval: cfg.AccessLog.FlushIntervalDuration(),
		WALDir:        cfg.AccessLog.WALDir,
		Logger:        logger,
	})
	if err != nil {
		return err
	}

	alsSrv, err := NewALSServer(ALSServerOptions{
		SocketPath:      cfg.Sockets.EdgeALSSocket,
		AllowedPeerUIDs: cfg.Sockets.AllowedPeerUIDs,
		Receiver:        alsReceiver,
		Logger:          logger,
	})
	if err != nil {
		return err
	}

	runners := []serve.Runner{edgeSnap, hb, syncSrv, alsReceiver, alsSrv}

	if cfg.Discovery.Address != "" {
		cidrs, err := cfg.Discovery.ParseAllowedCIDRs()
		if err != nil {
			return err
		}

		discSrv := discovery.NewServer(discovery.Options{
			MaxInflight:         cfg.Discovery.MaxInflight,
			AllowedPrivateCIDRs: cidrs,
		})
		runners = append(runners, NewDiscoveryServer(cfg.Discovery.Address, discSrv, logger))
	}

	return serve.Run(ctx, runners...)
}

func buildRateLimiter(cfg RateLimitConfig, peerCount func() int, logger *slog.Logger) (ratelimit.Limiter, []func() error, error) {
	switch strings.ToLower(cfg.Driver) {
	case "", "memory":
		return rlmem.New(), nil, nil
	case "redis":
		if cfg.RedisAddr == "" {
			return nil, nil, errors.New("rateLimit.redisAddr is required when rateLimit.driver is redis")
		}

		client, err := pkgredis.New(pkgredis.Config{
			Addrs:        []string{cfg.RedisAddr},
			Password:     cfg.RedisPass,
			DialTimeout:  20 * time.Millisecond,
			ReadTimeout:  20 * time.Millisecond,
			WriteTimeout: 20 * time.Millisecond,
		})
		if err != nil {
			return nil, nil, fmt.Errorf("create edge redis client: %w", err)
		}

		primary := rlredis.New(client)
		mode := ratelimit.FallbackMode(strings.ToLower(cfg.FallbackMode))
		fallback := ratelimit.NewFallback(primary, rlmem.New(), mode, peerCount, cfg.MinNodes, logger)

		return fallback, []func() error{client.Close}, nil
	default:
		return nil, nil, fmt.Errorf("unsupported rateLimit.driver %q", cfg.Driver)
	}
}

func buildSessionStore(cfg SessionConfig) (session.Store, []func() error, error) {
	switch strings.ToLower(cfg.Driver) {
	case "", "memory":
		return sessionmem.New(cfg.MaxEntries), nil, nil
	case "redis":
		if cfg.RedisAddr == "" {
			return nil, nil, errors.New("session.redisAddr is required when session.driver is redis")
		}

		client, err := pkgredis.New(pkgredis.Config{
			Addrs:        []string{cfg.RedisAddr},
			Password:     cfg.RedisPass,
			DialTimeout:  15 * time.Millisecond,
			ReadTimeout:  15 * time.Millisecond,
			WriteTimeout: 15 * time.Millisecond,
		})
		if err != nil {
			return nil, nil, fmt.Errorf("create edge session redis client: %w", err)
		}

		store := sessionredis.New(client, sessionredis.Options{
			HotCacheTTL:   cfg.HotCacheTTLDuration(),
			HotCacheLimit: cfg.MaxEntries,
		})

		return store, []func() error{client.Close}, nil
	default:
		return nil, nil, fmt.Errorf("unsupported session.driver %q", cfg.Driver)
	}
}

func buildAccessLogSink(cfg AccessLogConfig) (accesslog.Sink, []func() error, error) {
	switch strings.ToLower(cfg.Sink) {
	case "", "noop":
		return accesslog.NoopSink{}, nil, nil
	case "stdout":
		return accesslogstdout.New(os.Stdout), nil, nil
	case "clickhouse":
		conn, err := chdb.Open(chdb.Config{
			Addresses: cfg.ClickHouseAddresses,
			Database:  cfg.ClickHouseDatabase,
			Username:  cfg.ClickHouseUsername,
			Password:  cfg.ClickHousePassword,
		})
		if err != nil {
			return nil, nil, fmt.Errorf("open clickhouse accesslog sink: %w", err)
		}

		return accesslogch.New(conn), []func() error{conn.Close}, nil
	case "kafka":
		if len(cfg.KafkaBrokers) == 0 || cfg.KafkaTopic == "" {
			return nil, nil, errors.New("accessLog.kafkaBrokers and kafkaTopic are required when sink is kafka")
		}

		client, err := kgo.NewClient(kgo.SeedBrokers(cfg.KafkaBrokers...))
		if err != nil {
			return nil, nil, fmt.Errorf("create kafka sink client: %w", err)
		}

		return accesslogkafka.New(client, cfg.KafkaTopic), []func() error{
			func() error { client.Close(); return nil },
		}, nil
	default:
		return nil, nil, fmt.Errorf("unsupported accessLog.sink %q", cfg.Sink)
	}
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
