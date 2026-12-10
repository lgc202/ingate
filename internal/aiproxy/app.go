// Package aiproxy 装配模型与 MCP 请求链，管理组件启动和 Delta ADS 订阅生命周期。
// 本包不拥有领域资源或配置编译。
package aiproxy

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"path/filepath"

	"github.com/go-kratos/kratos/v3"
	kratoshttp "github.com/go-kratos/kratos/v3/transport/http"

	"github.com/lgc202/ingate/internal/aiproxy/conf"
	"github.com/lgc202/ingate/internal/aiproxy/handler"
	"github.com/lgc202/ingate/internal/aiproxy/pkg/accessreport"
	"github.com/lgc202/ingate/internal/aiproxy/pkg/aiconfig"
	"github.com/lgc202/ingate/internal/aiproxy/pkg/envoyclient"
	"github.com/lgc202/ingate/internal/aiproxy/server"
	"github.com/lgc202/ingate/internal/aiproxy/service/mcpproxy"
	"github.com/lgc202/ingate/internal/aiproxy/service/modelproxy"
	pkgconf "github.com/lgc202/ingate/internal/pkg/conf"
	logconfig "github.com/lgc202/ingate/internal/pkg/log"
	"github.com/lgc202/ingate/internal/pkg/unixsocket"
	"github.com/lgc202/ingate/internal/pkg/version"
)

const componentName = "ingate-ai-proxy"

// Run 加载启动配置并运行唯一的 Kratos App，直到 Context 取消或框架收到停止信号。
// HTTP 先停止接收并有界排空，再取消、等待 Loader，最后关闭出站连接池与发现连接。
// socket 目录由部署侧准备，监听器只在持锁时恢复归属当前用户的残留 socket。
func Run(ctx context.Context, configFile string) (runErr error) {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("start AI Proxy: %w", err)
	}

	config, err := loadConfig(configFile)
	if err != nil {
		return fmt.Errorf("load AI Proxy config: %w", err)
	}

	logger, closeLog, err := logconfig.New(pkgconf.ToLogConfig(config.GetLog()))
	if err != nil {
		return fmt.Errorf("initialize AI Proxy log: %w", err)
	}

	defer func() {
		if err := closeLog(); err != nil {
			runErr = errors.Join(runErr, fmt.Errorf("close AI Proxy log: %w", err))
		}
	}()
	logger = logger.With("service", componentName)

	loader, closeDiscovery, err := newConfigLoader(config.GetDiscovery(), logger)
	if err != nil {
		return err
	}

	defer func() {
		if err := closeDiscovery(); err != nil {
			runErr = errors.Join(runErr, fmt.Errorf("close AI discovery connection: %w", err))
		}
	}()

	var report server.AccessLogReporter
	if socket := config.GetAccessLogSocket(); socket != "" {
		reporter, err := accessreport.New(socket, logger)
		if err != nil {
			return err
		}

		reporter.Start(ctx)
		defer func() {
			if err := reporter.Close(); err != nil {
				runErr = errors.Join(runErr, fmt.Errorf("close ALS client: %w", err))
			}
		}()
		report = reporter
	}

	listener, err := unixsocket.Listen(config.GetServer().GetSocket())
	if err != nil {
		return err
	}

	defer func() {
		if err := listener.Close(); err != nil {
			runErr = errors.Join(runErr, fmt.Errorf("close AI ingress listener: %w", err))
		}
	}()

	app, closeIdle, err := newApp(ctx, config, listener, loader, logger, report)
	if err != nil {
		return err
	}

	defer closeIdle()

	if err := runApp(ctx, app, loader); err != nil {
		return fmt.Errorf("run AI Proxy: %w", err)
	}

	return nil
}

// NewHTTPServer 将原生出站 Client、模型与 MCP Service 和 Handler 装配到 Kratos HTTP Server。
// 调用方拥有 Listener 与 Loader：负责保护入口 socket 及目录、运行 Loader，
// 并在停止接收、排空 Server 后调用返回的清理函数释放出口空闲连接。
// 构造不开始接受请求或订阅配置；失败不关闭调用方的 Listener 或 Loader。
// Listener、Loader 与 Logger 由调用方的成功构造链保证有效。
// Server 从 Envoy 覆盖的内部 Header 恢复入口；入口信任依赖调用方保护 Unix socket。
func NewHTTPServer(
	listener net.Listener,
	loader *aiconfig.Loader,
	egressSocket string,
	maxRequestBodyBytes int64,
	logger *slog.Logger,
	report server.AccessLogReporter,
) (*kratoshttp.Server, func(), error) {
	if maxRequestBodyBytes <= 0 {
		return nil, nil, errors.New("request body limit must be positive")
	}

	if !filepath.IsAbs(egressSocket) {
		return nil, nil, errors.New("egress socket must be an absolute path")
	}

	client := envoyclient.New(egressSocket)

	service := modelproxy.New(loader, client)
	modelProxyHandler := handler.NewModelProxy(service, maxRequestBodyBytes, logger)
	mcpService := mcpproxy.New(loader, client, logger)
	mcpProxyHandler := handler.NewMCPProxy(mcpService, maxRequestBodyBytes, logger)

	httpServer := server.New(listener, server.Handlers{
		ModelProxy: modelProxyHandler, MCPProxy: mcpProxyHandler, AccessLogs: report,
	}, logger)

	return httpServer, client.CloseIdleConnections, nil
}

func newApp(
	ctx context.Context,
	config *conf.Bootstrap,
	listener net.Listener,
	loader *aiconfig.Loader,
	logger *slog.Logger,
	report server.AccessLogReporter,
) (*kratos.App, func(), error) {
	httpServer, closeIdle, err := NewHTTPServer(
		listener,
		loader,
		config.GetEnvoy().GetEgressSocket(),
		config.GetServer().GetMaxRequestBodyBytes(),
		logger,
		report,
	)
	if err != nil {
		return nil, nil, err
	}

	app := kratos.New(
		kratos.Context(ctx),
		kratos.Name(componentName),
		kratos.Version(version.Get().String()),
		kratos.Logger(logger),
		kratos.StopTimeout(config.GetServer().GetShutdownTimeout().AsDuration()),
		kratos.Server(httpServer),
	)

	return app, closeIdle, nil
}

func runApp(ctx context.Context, app *kratos.App, loader *aiconfig.Loader) error {
	// 正常信号退出时，ADS 订阅活到 HTTP 排空结束；其生命周期仍由本次运行拥有。
	// WithoutCancel 只解除父取消，下面的显式取消与等待覆盖 App 的正常和失败返回。
	watchCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	defer cancel()
	done := make(chan error, 1)
	go func() {
		err := loader.Run(watchCtx)
		if err != nil && !errors.Is(err, context.Canceled) {
			err = errors.Join(err, app.Stop())
		}

		done <- err
	}()

	appErr := app.Run()
	cancel()
	loaderErr := <-done
	if errors.Is(loaderErr, context.Canceled) {
		loaderErr = nil
	}

	return errors.Join(appErr, loaderErr)
}
