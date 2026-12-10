package xds

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"runtime/debug"
	"sync/atomic"
	"time"

	discoveryv3 "github.com/envoyproxy/go-control-plane/envoy/service/discovery/v3"
	resourcev3 "github.com/envoyproxy/go-control-plane/pkg/resource/v3"
	deltav3 "github.com/envoyproxy/go-control-plane/pkg/server/delta/v3"
	"github.com/go-logr/logr"
	"github.com/grpc-ecosystem/go-grpc-middleware/v2/interceptors/recovery"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/keepalive"
	"google.golang.org/grpc/status"
	"sigs.k8s.io/controller-runtime/pkg/manager"
)

// Server 在 Manager 生命周期内提供 Delta ADS gRPC 服务。
type Server struct {
	address   string
	publisher *Publisher
	logger    logr.Logger
	listening atomic.Bool
}

// adsServer 只实现 Delta ADS；不保留 SotW 兼容入口。
type adsServer struct {
	discoveryv3.UnimplementedAggregatedDiscoveryServiceServer
	server deltav3.Server
}

var (
	_ manager.Runnable                             = (*Server)(nil)
	_ manager.LeaderElectionRunnable               = (*Server)(nil)
	_ discoveryv3.AggregatedDiscoveryServiceServer = (*adsServer)(nil)
)

// NewServer 保存 ADS 服务的监听和发布配置。
func NewServer(address string, publisher *Publisher, logger logr.Logger) *Server {
	return &Server{address: address, publisher: publisher, logger: logger}
}

// Start 提供 ADS 服务，直至 Manager 取消或服务异常退出。
func (s *Server) Start(ctx context.Context) error {
	listener, err := net.Listen("tcp", s.address)
	if err != nil {
		return fmt.Errorf("listen for xDS on %q: %w", s.address, err)
	}

	grpcServer := s.newGRPCServer(ctx)
	s.listening.Store(true)
	defer s.listening.Store(false)

	// gRPC Serve 阻塞；这一个 goroutine 由 Start 等待，取消时强制结束长连接。
	serveErr := make(chan error, 1)
	go func() {
		serveErr <- grpcServer.Serve(listener)
	}()

	select {
	case err := <-serveErr:
		grpcServer.Stop()
		return serveError(err)
	case <-ctx.Done():
		grpcServer.Stop()
		return serveError(<-serveErr)
	}
}

// NeedLeaderElection 使 ADS 与共享数据面 Controller 同属活动 Manager。
func (s *Server) NeedLeaderElection() bool {
	return true
}

// CheckReady 要求 xDS 正在监听且两个缓存均已安装首份有效配置，合法空配置也可就绪。
func (s *Server) CheckReady(_ *http.Request) error {
	if !s.listening.Load() {
		return errors.New("xDS server is not listening")
	}

	return s.publisher.checkReady()
}

func (s *Server) newGRPCServer(ctx context.Context) *grpc.Server {
	recoverPanic := recovery.WithRecoveryHandler(func(value any) error {
		s.logger.Error(nil, "xDS RPC failed", "panic", value, "stack", string(debug.Stack()))

		return status.Error(codes.Internal, "xDS request failed")
	})
	options := []grpc.ServerOption{
		grpc.ChainStreamInterceptor(recovery.StreamServerInterceptor(recoverPanic)),
		grpc.ChainUnaryInterceptor(recovery.UnaryServerInterceptor(recoverPanic)),
		grpc.KeepaliveParams(keepalive.ServerParameters{Time: 2 * time.Minute, Timeout: 20 * time.Second}),
		grpc.KeepaliveEnforcementPolicy(keepalive.EnforcementPolicy{MinTime: 30 * time.Second}),
		grpc.MaxConcurrentStreams(128),
	}
	callbacks := newCallbacks(s.logger)
	callbacks.security = s.publisher.security
	if callbacks.security != nil {
		options = append(options, grpc.Creds(callbacks.security.credentials))
	}

	server := grpc.NewServer(options...)
	discoveryv3.RegisterAggregatedDiscoveryServiceServer(server, &adsServer{
		server: deltav3.NewServer(ctx, s.publisher.cache, callbacks),
	})

	return server
}

// DeltaAggregatedResources 把资源订阅、版本对账和差异发送交给 go-control-plane。
func (s *adsServer) DeltaAggregatedResources(
	stream discoveryv3.AggregatedDiscoveryService_DeltaAggregatedResourcesServer,
) error {
	return s.server.DeltaStreamHandler(stream, resourcev3.AnyType)
}

func serveError(err error) error {
	if err == nil || errors.Is(err, grpc.ErrServerStopped) {
		return nil
	}

	return fmt.Errorf("serve xDS: %w", err)
}
