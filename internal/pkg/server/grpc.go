package server

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"runtime/debug"
	"time"

	"github.com/grpc-ecosystem/go-grpc-middleware/v2/interceptors/recovery"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// GRPCConfig 配置 GRPCServer 的监听目标、停机超时、日志器与原生 gRPC 选项。
// Listener 非空时直接使用该监听器（例如 UDS 或 bufconn），否则监听 Addr 指定的 TCP 地址。
type GRPCConfig struct {
	Name            string
	Addr            string
	Listener        net.Listener
	ShutdownTimeout time.Duration
	Logger          *slog.Logger
	Options         []grpc.ServerOption
}

// GRPCServer 封装 grpc.Server 的构建、回调注册与有界优雅停机。
type GRPCServer struct {
	name            string
	addr            string
	srv             *grpc.Server
	listener        net.Listener
	shutdownTimeout time.Duration
	logger          *slog.Logger
}

// NewGRPCServer 构造 GRPCServer 并通过可选回调注册业务 gRPC 服务，但不开始监听端口。
func NewGRPCServer(cfg GRPCConfig, register func(grpc.ServiceRegistrar)) *GRPCServer {
	logger := cfg.Logger
	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}

	srv := grpc.NewServer(cfg.Options...)
	if register != nil {
		register(srv)
	}

	return &GRPCServer{
		name:            cmp.Or(cfg.Name, "gRPC server"),
		addr:            cfg.Addr,
		srv:             srv,
		listener:        cfg.Listener,
		shutdownTimeout: cmp.Or(cfg.ShutdownTimeout, defaultShutdownTimeout),
		logger:          logger,
	}
}

// GRPCRecoveryOptions 返回同时覆盖 Unary 与 Stream 的 panic 恢复拦截器选项。
// 发生 panic 时只向调用方返回脱敏后的 Internal 错误，并将完整堆栈写入日志。
func GRPCRecoveryOptions(logger *slog.Logger, message string) []grpc.ServerOption {
	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}

	clientMsg := cmp.Or(message, "internal server error")
	recoverPanic := recovery.WithRecoveryHandlerContext(func(ctx context.Context, value any) error {
		logger.ErrorContext(ctx, "gRPC handler panicked", "panic", value, "stack", string(debug.Stack()))

		return status.Error(codes.Internal, clientMsg)
	})

	return []grpc.ServerOption{
		grpc.ChainUnaryInterceptor(recovery.UnaryServerInterceptor(recoverPanic)),
		grpc.ChainStreamInterceptor(recovery.StreamServerInterceptor(recoverPanic)),
	}
}

// Addr 返回 gRPC 服务配置的监听地址；使用外部监听器且未设置 Addr 时返回监听器地址。
func (s *GRPCServer) Addr() string {
	if s.addr != "" {
		return s.addr
	}

	if s.listener != nil {
		return s.listener.Addr().String()
	}

	return ""
}

// Server 返回底层 *grpc.Server 实例。
func (s *GRPCServer) Server() *grpc.Server {
	return s.srv
}

// Run 启动 gRPC 服务并在 ctx 取消时执行有界优雅停机。
func (s *GRPCServer) Run(ctx context.Context) error {
	if s.listener != nil {
		return s.Serve(ctx, s.listener)
	}

	listener, err := (&net.ListenConfig{}).Listen(ctx, "tcp", s.addr)
	if err != nil {
		return fmt.Errorf("listen %s: %w", s.addr, err)
	}

	return s.Serve(ctx, listener)
}

// Serve 在指定监听器上运行 gRPC 服务，并在 ctx 取消时执行有界优雅停机。
// 超过 ShutdownTimeout 仍未排空时调用 Stop 强制断开连接，不无限阻塞退出链路。
func (s *GRPCServer) Serve(ctx context.Context, listener net.Listener) error {
	s.logger.InfoContext(ctx, s.name+" listening", slog.String("addr", listener.Addr().String()))

	done := make(chan error, 1)
	go func() {
		done <- s.srv.Serve(listener)
	}()

	var err error
	select {
	case err = <-done:
		s.srv.Stop()
	case <-ctx.Done():
		drained := make(chan struct{})
		go func() {
			s.srv.GracefulStop()
			close(drained)
		}()

		timer := time.NewTimer(s.shutdownTimeout)
		defer timer.Stop()

		select {
		case <-drained:
			err = <-done
		case <-timer.C:
			s.logger.WarnContext(context.WithoutCancel(ctx), s.name+" shutdown deadline exceeded")
			s.srv.Stop()
			err = <-done
		}
	}

	if err != nil && !errors.Is(err, grpc.ErrServerStopped) {
		return fmt.Errorf("serve %s: %w", s.name, err)
	}

	return nil
}
