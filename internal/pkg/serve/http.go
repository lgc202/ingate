package serve

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"time"
)

// HTTPConfig 配置 HTTPServer 的监听目标、协议开关、超时与日志器。
// Listener 非空时直接使用该监听器（例如 UDS 或测试监听器），否则监听 Addr 指定的 TCP 地址。
type HTTPConfig struct {
	Name              string
	Addr              string
	Listener          net.Listener
	H2C               bool
	ReadHeaderTimeout time.Duration
	ShutdownTimeout   time.Duration
	Logger            *slog.Logger
}

// HTTPServer 封装标准库 http.Server 的启动、连接上下文管理与有界优雅停机。
type HTTPServer struct {
	name            string
	srv             *http.Server
	listener        net.Listener
	shutdownTimeout time.Duration
	logger          *slog.Logger
}

// NewHTTPServer 构造 HTTPServer，但不开始监听端口。
func NewHTTPServer(cfg HTTPConfig, handler http.Handler) *HTTPServer {
	logger := cfg.Logger
	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}

	srv := &http.Server{
		Addr:              cfg.Addr,
		Handler:           handler,
		ReadHeaderTimeout: cmp.Or(cfg.ReadHeaderTimeout, defaultReadHeaderTimeout),
	}
	if cfg.H2C {
		var protocols http.Protocols
		protocols.SetHTTP1(true)
		protocols.SetUnencryptedHTTP2(true)
		srv.Protocols = &protocols
	}

	return &HTTPServer{
		name:            cmp.Or(cfg.Name, "HTTP server"),
		srv:             srv,
		listener:        cfg.Listener,
		shutdownTimeout: cmp.Or(cfg.ShutdownTimeout, defaultShutdownTimeout),
		logger:          logger,
	}
}

// Addr 返回 HTTP 服务配置的监听地址；使用外部监听器且未设置 Addr 时返回监听器地址。
func (s *HTTPServer) Addr() string {
	if s.srv.Addr != "" {
		return s.srv.Addr
	}

	if s.listener != nil {
		return s.listener.Addr().String()
	}

	return ""
}

// Handler 返回挂载在 HTTP 服务上的根处理器。
func (s *HTTPServer) Handler() http.Handler {
	return s.srv.Handler
}

// Run 启动 HTTP 服务并在 ctx 取消时执行有界优雅停机。
func (s *HTTPServer) Run(ctx context.Context) error {
	if s.listener != nil {
		return s.Serve(ctx, s.listener)
	}

	listener, err := (&net.ListenConfig{}).Listen(ctx, "tcp", s.srv.Addr)
	if err != nil {
		return fmt.Errorf("listen %s: %w", s.srv.Addr, err)
	}

	return s.Serve(ctx, listener)
}

// Serve 在指定监听器上运行 HTTP 服务，并在 ctx 取消时执行有界优雅停机。
// 若排空超时，会取消所有连接上下文并强制关闭底层连接。
func (s *HTTPServer) Serve(ctx context.Context, listener net.Listener) error {
	connCtx, cancelConns := context.WithCancel(context.Background())
	defer cancelConns()

	s.srv.BaseContext = func(net.Listener) context.Context { return connCtx }
	s.logger.InfoContext(ctx, s.name+" listening", slog.String("addr", listener.Addr().String()))

	serveDone := make(chan error, 1)
	go func() {
		err := s.srv.Serve(listener)
		if errors.Is(err, http.ErrServerClosed) {
			err = nil
		}

		serveDone <- err
	}()

	var serveErr error
	var serveExited bool
	select {
	case <-ctx.Done():
	case serveErr = <-serveDone:
		serveExited = true
	}

	shutdownCtx, cancelShutdown := context.WithTimeout(context.Background(), s.shutdownTimeout)
	defer cancelShutdown()

	shutdownErr := s.srv.Shutdown(shutdownCtx)
	if errors.Is(shutdownErr, context.DeadlineExceeded) {
		cancelConns()
		shutdownErr = s.srv.Close()
	}

	if !serveExited {
		serveErr = <-serveDone
	}

	return errors.Join(serveErr, shutdownErr)
}
