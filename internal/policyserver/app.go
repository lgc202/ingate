// Package policyserver 运行数据面私有策略服务，按策略域组织并挂载 Envoy 与内部 gRPC 扩展。
//
// 启动与请求链路：
//
//	Run() [app.go]
//	  ├─ loadConfig()              [config.go]            加载并校验启动 YAML
//	  ├─ redisclient.New() + Ping                         连接并探测 Redis
//	  ├─ unixsocket.Listen()                              监听策略服务 UDS
//	  ├─ ratelimit.NewService       [ratelimit/service.go]        注册 Envoy v3 RateLimitService（HTTP 路由限流）
//	  ├─ ratelimit.NewPolicyService [ratelimit/policy_service.go] 注册内部 policy.v1.RateLimitService（AI/MCP/调用方限流与配额）
//	  └─ serve()                   [app.go]               运行唯一 gRPC Server 并在退出时限时排空在途 RPC
package policyserver

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"runtime/debug"
	"time"

	envoyrls "github.com/envoyproxy/go-control-plane/envoy/service/ratelimit/v3"
	"github.com/grpc-ecosystem/go-grpc-middleware/v2/interceptors/recovery"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	policyv1 "github.com/lgc202/ingate/api/policy/v1"
	logconfig "github.com/lgc202/ingate/internal/pkg/log"
	redisclient "github.com/lgc202/ingate/internal/pkg/redis"
	"github.com/lgc202/ingate/internal/pkg/unixsocket"
	"github.com/lgc202/ingate/internal/policyserver/ratelimit"
)

// Run 探测 Redis 后启动策略服务，并在退出时排空在途 RPC。
func Run(ctx context.Context, path string) (runErr error) {
	config, err := loadConfig(path)
	if err != nil {
		return err
	}

	logger, closeLog, err := logconfig.New(config.GetLog())
	if err != nil {
		return fmt.Errorf("create policy server logger: %w", err)
	}

	defer func() {
		if err := closeLog(); err != nil {
			runErr = errors.Join(runErr, fmt.Errorf("close policy server log: %w", err))
		}
	}()

	logger = logger.With("service", "ingate-policy-server")
	serverConfig := config.GetServer()
	socket := serverConfig.GetSocket()

	client, err := redisclient.New(config.GetRedis())
	if err != nil {
		return err
	}

	defer func() {
		if err := client.Close(); err != nil {
			runErr = errors.Join(runErr, fmt.Errorf("close policy server Redis client: %w", err))
		}
	}()

	pingCtx, cancel := context.WithTimeout(ctx, config.GetRedis().GetPingTimeout().AsDuration())
	ping := client.Ping(pingCtx)
	cancel()
	if err := ping.Err(); err != nil {
		return fmt.Errorf("verify policy server Redis connection: %w", err)
	}

	listener, err := unixsocket.Listen(socket)
	if err != nil {
		return err
	}

	defer func() {
		if err := listener.Close(); err != nil {
			runErr = errors.Join(runErr, fmt.Errorf("close policy server listener: %w", err))
		}
	}()

	server := newServer(logger)
	checkConcurrency := cmp.Or(serverConfig.GetMaxConcurrentCheck(), serverConfig.GetMaxConcurrentRls())
	envoyrls.RegisterRateLimitServiceServer(server, ratelimit.NewService(client, logger, serverConfig.GetMaxConcurrentRls()))
	policyv1.RegisterRateLimitServiceServer(server, ratelimit.NewPolicyService(client, logger, checkConcurrency))

	logger.InfoContext(ctx, "policy server listening", "socket", socket)

	return serve(ctx, server, listener, serverConfig.GetShutdownTimeout().AsDuration(), logger)
}

func newServer(logger *slog.Logger) *grpc.Server {
	recoverPanic := recovery.WithRecoveryHandlerContext(func(ctx context.Context, value any) error {
		logger.ErrorContext(ctx, "policy server handler panicked", "panic", value, "stack", string(debug.Stack()))

		return status.Error(codes.Internal, "policy server internal error")
	})

	return grpc.NewServer(
		grpc.MaxRecvMsgSize(1<<20),
		grpc.WaitForHandlers(true),
		grpc.UnaryInterceptor(recovery.UnaryServerInterceptor(recoverPanic)),
	)
}

func serve(ctx context.Context, server *grpc.Server, listener net.Listener, timeout time.Duration, logger *slog.Logger) error {
	done := make(chan error, 1)
	go func() { done <- server.Serve(listener) }()

	var err error
	select {
	case err = <-done:
		server.Stop()
	case <-ctx.Done():
		drained := make(chan struct{})
		go func() {
			server.GracefulStop()
			close(drained)
		}()

		timer := time.NewTimer(timeout)
		defer timer.Stop()

		select {
		case <-drained:
		case <-timer.C:
			logger.WarnContext(context.WithoutCancel(ctx), "policy server shutdown deadline exceeded")
			server.Stop()
			<-drained
		}

		err = <-done
	}

	if err != nil && !errors.Is(err, grpc.ErrServerStopped) {
		return fmt.Errorf("serve policy server: %w", err)
	}

	return nil
}
