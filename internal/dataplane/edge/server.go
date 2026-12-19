package edge

import (
	"fmt"
	"log/slog"
	"time"

	extprocsvcv3 "github.com/envoyproxy/go-control-plane/envoy/service/ext_proc/v3"
	"google.golang.org/grpc"

	"github.com/lgc202/ingate/internal/dataplane/edge/als"
	"github.com/lgc202/ingate/internal/dataplane/edge/discovery"
	"github.com/lgc202/ingate/internal/dataplane/edge/extproc"
	"github.com/lgc202/ingate/internal/dataplane/edge/policy"
	controlv1 "github.com/lgc202/ingate/internal/pkg/rpc/gen/control/v1"
	policyv1 "github.com/lgc202/ingate/internal/pkg/rpc/gen/policy/v1"
	"github.com/lgc202/ingate/internal/pkg/serve"
)

// SyncServerOptions 配置 edge-sync.sock 热路径 gRPC 服务端（限流 + ext_proc）。
type SyncServerOptions struct {
	SocketPath      string
	AllowedPeerUIDs []uint32
	Policy          *policy.Service
	ExtProc         *extproc.Server
	Logger          *slog.Logger
}

// NewSyncServer 在 edge-sync.sock 上创建挂载 policy 与 ext_proc 的 UDS gRPC Server。
func NewSyncServer(opts SyncServerOptions) (*serve.GRPCServer, error) {
	var unixOpts []serve.UnixOption
	if len(opts.AllowedPeerUIDs) > 0 {
		unixOpts = append(unixOpts, serve.WithAllowedPeerUIDs(opts.AllowedPeerUIDs...))
	}

	listener, err := serve.ListenUnix(opts.SocketPath, unixOpts...)
	if err != nil {
		return nil, fmt.Errorf("listen edge-sync socket %q: %w", opts.SocketPath, err)
	}

	return serve.NewGRPCServer(serve.GRPCConfig{
		Name:            "edge-sync gRPC server",
		Listener:        listener,
		ShutdownTimeout: 5 * time.Second,
		Logger:          opts.Logger,
		Options:         serve.GRPCRecoveryOptions(opts.Logger, "edge sync RPC failed"),
	}, func(registrar grpc.ServiceRegistrar) {
		if opts.Policy != nil {
			policyv1.RegisterRateLimitServiceServer(registrar, opts.Policy)
		}

		if opts.ExtProc != nil {
			extprocsvcv3.RegisterExternalProcessorServer(registrar, opts.ExtProc)
		}
	}), nil
}

// ALSServerOptions 配置 edge-als.sock 异步日志面 gRPC 服务端。
type ALSServerOptions struct {
	SocketPath      string
	AllowedPeerUIDs []uint32
	Receiver        *als.Receiver
	Logger          *slog.Logger
}

// NewALSServer 在 edge-als.sock 上创建挂载 Envoy ALS、ModelLog 与 MCPLog 的 UDS gRPC Server。
func NewALSServer(opts ALSServerOptions) (*serve.GRPCServer, error) {
	var unixOpts []serve.UnixOption
	if len(opts.AllowedPeerUIDs) > 0 {
		unixOpts = append(unixOpts, serve.WithAllowedPeerUIDs(opts.AllowedPeerUIDs...))
	}

	listener, err := serve.ListenUnix(opts.SocketPath, unixOpts...)
	if err != nil {
		return nil, fmt.Errorf("listen edge-als socket %q: %w", opts.SocketPath, err)
	}

	return serve.NewGRPCServer(serve.GRPCConfig{
		Name:            "edge-als gRPC server",
		Listener:        listener,
		ShutdownTimeout: 5 * time.Second,
		Logger:          opts.Logger,
		Options:         serve.GRPCRecoveryOptions(opts.Logger, "edge ALS RPC failed"),
	}, func(registrar grpc.ServiceRegistrar) {
		if opts.Receiver != nil {
			opts.Receiver.RegisterGRPC(registrar)
		}
	}), nil
}

// NewDiscoveryServer 在独立管理端口上创建私网探测 gRPC Server（与热路径 edge-sync.sock 物理隔离）。
func NewDiscoveryServer(addr string, srv *discovery.Server, logger *slog.Logger) *serve.GRPCServer {
	return serve.NewGRPCServer(serve.GRPCConfig{
		Name:            "edge discovery gRPC server",
		Addr:            addr,
		ShutdownTimeout: 5 * time.Second,
		Logger:          logger,
		Options:         serve.GRPCRecoveryOptions(logger, "edge discovery RPC failed"),
	}, func(registrar grpc.ServiceRegistrar) {
		controlv1.RegisterControlServiceServer(registrar, srv)
	})
}
