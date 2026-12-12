// Package policy 运行数据面私有策略服务（Envoy RateLimitService），基于 Redis 执行 HTTP 路由限流判定。
//
// 启动与请求链路：
//
//	Run() [app.go]
//	  ├─ loadConfig()        [config.go]         加载并校验启动 YAML
//	  ├─ redisclient.New() + Ping                连接并探测 Redis
//	  ├─ unixsocket.Listen()                     监听 Envoy RLS UDS
//	  ├─ rls.New()           [rls/server.go]     注册 Envoy v3 RateLimitService
//	  │    └─ ShouldRateLimit -> parseRequest [rls/descriptor.go] -> ratelimit.AllowRequests (Redis)
//	  └─ serve()             [app.go]            运行 gRPC Server 并在退出时限时排空在途 RPC
package policy

import (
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

	pkgconf "github.com/lgc202/ingate/internal/pkg/conf"
	logconfig "github.com/lgc202/ingate/internal/pkg/log"
	"github.com/lgc202/ingate/internal/pkg/ratelimit"
	redisclient "github.com/lgc202/ingate/internal/pkg/redis"
	"github.com/lgc202/ingate/internal/pkg/unixsocket"
	"github.com/lgc202/ingate/internal/policy/rls"
)

// Run 探测 Redis 后启动 HTTP RLS，并在退出时排空在途 RPC。
func Run(ctx context.Context, path string) (runErr error) {
	config, err := loadConfig(path)
	if err != nil {
		return err
	}

	logger, closeLog, err := logconfig.New(pkgconf.ToLogConfig(config.GetLog()))
	if err != nil {
		return fmt.Errorf("create policy logger: %w", err)
	}

	defer func() {
		if err := closeLog(); err != nil {
			runErr = errors.Join(runErr, fmt.Errorf("close policy log: %w", err))
		}
	}()

	logger = logger.With("service", "ingate-policy")
	serverConfig := config.GetServer()
	socket := serverConfig.GetRlsSocket()

	client, err := redisclient.New(pkgconf.ToRedisConfig(config.GetRedis()))
	if err != nil {
		return err
	}

	defer func() {
		if err := client.Close(); err != nil {
			runErr = errors.Join(runErr, fmt.Errorf("close policy Redis client: %w", err))
		}
	}()

	pingCtx, cancel := context.WithTimeout(ctx, config.GetRedis().GetPingTimeout().AsDuration())
	ping := client.Ping(pingCtx)
	cancel()
	if err := ping.Err(); err != nil {
		return fmt.Errorf("verify policy Redis connection: %w", err)
	}

	listener, err := unixsocket.Listen(socket)
	if err != nil {
		return err
	}

	defer func() {
		if err := listener.Close(); err != nil {
			runErr = errors.Join(runErr, fmt.Errorf("close policy RLS listener: %w", err))
		}
	}()

	engine := ratelimit.New(client)
	server := newServer(logger)
	envoyrls.RegisterRateLimitServiceServer(server, rls.New(engine, logger, serverConfig.GetMaxConcurrentRls()))

	logger.InfoContext(ctx, "policy RLS listening", "socket", socket)

	return serve(ctx, server, listener, serverConfig.GetShutdownTimeout().AsDuration(), logger)
}

func newServer(logger *slog.Logger) *grpc.Server {
	recoverPanic := recovery.WithRecoveryHandlerContext(func(ctx context.Context, value any) error {
		logger.ErrorContext(ctx, "policy RLS handler panicked", "panic", value, "stack", string(debug.Stack()))

		return status.Error(codes.Internal, "rate limit service internal error")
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
			logger.WarnContext(ctx, "policy RLS shutdown deadline exceeded")
			server.Stop()
		}

		err = <-done
	}

	if err != nil && !errors.Is(err, grpc.ErrServerStopped) {
		return fmt.Errorf("serve policy RLS: %w", err)
	}

	return nil
}
