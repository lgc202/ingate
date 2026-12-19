// Package server 实现控制面的 Delta ADS gRPC 服务、多实例组快照发布缓存、mTLS 鉴权与双向心跳聚合。
package server

import (
	"context"
	"log/slog"
	"time"

	discoveryv3 "github.com/envoyproxy/go-control-plane/envoy/service/discovery/v3"
	resourcev3 "github.com/envoyproxy/go-control-plane/pkg/resource/v3"
	deltav3 "github.com/envoyproxy/go-control-plane/pkg/server/delta/v3"
	"google.golang.org/grpc"
	"google.golang.org/grpc/keepalive"

	controlv1 "github.com/lgc202/ingate/internal/pkg/rpc/gen/control/v1"
	"github.com/lgc202/ingate/internal/pkg/serve"
)

// RegisterOptions 描述注册 Delta ADS 与控制面心跳 gRPC 服务所需的依赖。
type RegisterOptions struct {
	Publisher       *Publisher
	ControlService  *ControlService
	Security        *Security
	AllowInsecureAI bool
	Logger          *slog.Logger
	OnNACK          func(nodeID, typeURL, reason string)
}

// Options 描述控制面 Delta ADS 与双向心跳 gRPC Server 装配参数。
type Options struct {
	Address         string
	Publisher       *Publisher
	ControlService  *ControlService
	Security        *Security
	AllowInsecureAI bool
	Logger          *slog.Logger
	OnNACK          func(nodeID, typeURL, reason string)
}

type adsServer struct {
	discoveryv3.UnimplementedAggregatedDiscoveryServiceServer
	server deltav3.Server
}

var _ discoveryv3.AggregatedDiscoveryServiceServer = (*adsServer)(nil)

// New 构造挂载 Delta ADS 与 ControlService 的控制面 gRPC Runner。
func New(ctx context.Context, opts Options) *serve.GRPCServer {
	logger := opts.Logger
	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}

	grpcOpts := append(
		serve.GRPCRecoveryOptions(logger, "xDS request failed"),
		grpc.KeepaliveParams(keepalive.ServerParameters{Time: 2 * time.Minute, Timeout: 20 * time.Second}),
		grpc.KeepaliveEnforcementPolicy(keepalive.EnforcementPolicy{MinTime: 30 * time.Second}),
		grpc.MaxConcurrentStreams(128),
	)
	if opts.Security != nil {
		grpcOpts = append(grpcOpts, grpc.Creds(opts.Security.Credentials()))
	}

	return serve.NewGRPCServer(serve.GRPCConfig{
		Name:            "control-plane xDS server",
		Addr:            opts.Address,
		ShutdownTimeout: 5 * time.Second,
		Logger:          logger,
		Options:         grpcOpts,
	}, func(registrar grpc.ServiceRegistrar) {
		RegisterGRPC(ctx, registrar, RegisterOptions{
			Publisher:       opts.Publisher,
			ControlService:  opts.ControlService,
			Security:        opts.Security,
			AllowInsecureAI: opts.AllowInsecureAI,
			Logger:          logger,
			OnNACK:          opts.OnNACK,
		})
	})
}

// RegisterGRPC 将 Delta ADS 与 ControlService 注册到由组合根管理的 gRPC Server。
func RegisterGRPC(ctx context.Context, registrar grpc.ServiceRegistrar, opts RegisterOptions) {
	if ctx == nil {
		ctx = context.Background()
	}

	cb := newCallbacks(opts.Logger, opts.Security, opts.AllowInsecureAI, opts.OnNACK)
	discoveryv3.RegisterAggregatedDiscoveryServiceServer(registrar, &adsServer{
		server: deltav3.NewServer(ctx, opts.Publisher.Cache(), cb),
	})

	if opts.ControlService != nil {
		controlv1.RegisterControlServiceServer(registrar, opts.ControlService)
	}
}

// DeltaAggregatedResources 处理 Envoy / AI / Edge 的 Delta ADS 双向订阅流。
func (s *adsServer) DeltaAggregatedResources(
	stream discoveryv3.AggregatedDiscoveryService_DeltaAggregatedResourcesServer,
) error {
	return s.server.DeltaStreamHandler(stream, resourcev3.AnyType)
}
