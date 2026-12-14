// Package aiproxy 装配模型与 MCP 请求链，管理组件启动和 Delta ADS 订阅生命周期。
// 本包不拥有领域资源或配置编译。
//
// 启动装配：
//
//	Run() [app.go]
//	  ├─ loadConfig()            [config.go]        加载并校验启动 YAML
//	  ├─ xds.Dial()              [xds/client.go]    连接 Controller Delta ADS
//	  ├─ ratelimit.Dial()        [ratelimit/client.go] 连接本地 policy-server（可选）
//	  ├─ newAccessLogReporter()  [accesslog.go]     启动 ALS 异步日志上报（可选）
//	  ├─ unixsocket.Listen()                        监听 Envoy 入口 UDS
//	  ├─ newServer()             [server.go]        装配 Envoy 出口连接池、model/mcp 代理与协议分流
//	  └─ runApp()                [app.go]           并发运行 xds.Client.Run() 与 HTTP Server
//
// 请求处理：
//
//	Envoy 入口 UDS -> newHTTPServer [server.go] (按 X-Ingate-AI-Entry-Protocol 分流)
//	  ├─ "model" -> model.Proxy [model/proxy.go]
//	  │               ├─ xds.Client.Snapshot() [xds/snapshot.go]    鉴权选路
//	  │               ├─ ratelimit.Client      [ratelimit/client.go] 路由/调用方限流判定
//	  │               ├─ openai.go             校验请求体与改写模型名
//	  │               ├─ Envoy 出口 UDS         流式/非流式转发上游
//	  │               ├─ usage.go              提取 Token 用量
//	  │               └─ accesslog.go          异步上报 ALS
//	  └─ "mcp"   -> mcp.Proxy   [mcp/proxy.go]
//	                  ├─ xds.Client.Snapshot() [xds/snapshot.go]    鉴权选路由
//	                  ├─ protocol.go           校验 MCP 协议头与 JSON-RPC
//	                  ├─ ratelimit.Client      [ratelimit/client.go] 路由/调用方限流判定
//	                  ├─ catalog.go            tools/list 并发抓取与聚合
//	                  ├─ forward.go            tools/call 流式转发到 Envoy 出口 UDS
//	                  └─ accesslog.go          异步上报 ALS
package aiproxy

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"time"

	"github.com/go-kratos/kratos/v3"
	kratoshttp "github.com/go-kratos/kratos/v3/transport/http"

	"github.com/lgc202/ingate/internal/aiproxy/mcp"
	"github.com/lgc202/ingate/internal/aiproxy/model"
	"github.com/lgc202/ingate/internal/aiproxy/ratelimit"
	"github.com/lgc202/ingate/internal/aiproxy/xds"
	logconfig "github.com/lgc202/ingate/internal/pkg/log"
	"github.com/lgc202/ingate/internal/pkg/unixsocket"
	"github.com/lgc202/ingate/internal/pkg/version"
)

const componentName = "ingate-ai-proxy"

type serverOptions struct {
	listener            net.Listener
	xds                 *xds.Client
	egressSocket        string
	maxRequestBodyBytes int64
	logger              *slog.Logger
	reporter            accessLogSink
	rateLimiter         *ratelimit.Client
}

// Run 加载启动配置并运行唯一的 Kratos App，直到 Context 取消或框架收到停止信号。
// HTTP 先停止接收并有界排空，再取消、等待 xDS 订阅，最后关闭出站连接池与发现连接。
// socket 目录由部署侧准备，监听器只在持锁时恢复归属当前用户的残留 socket。
func Run(ctx context.Context, configFile string) (runErr error) {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("start AI Proxy: %w", err)
	}

	config, err := loadConfig(configFile)
	if err != nil {
		return fmt.Errorf("load AI Proxy config: %w", err)
	}

	logger, closeLog, err := logconfig.New(config.GetLog())
	if err != nil {
		return fmt.Errorf("initialize AI Proxy log: %w", err)
	}

	defer func() {
		if err := closeLog(); err != nil {
			runErr = errors.Join(runErr, fmt.Errorf("close AI Proxy log: %w", err))
		}
	}()
	logger = logger.With("service", componentName)

	xdsClient, err := xds.Dial(config.GetDiscovery(), logger)
	if err != nil {
		return err
	}

	defer func() {
		if err := xdsClient.Close(); err != nil {
			runErr = errors.Join(runErr, fmt.Errorf("close AI discovery connection: %w", err))
		}
	}()

	var rateLimiter *ratelimit.Client
	if socket := config.GetPolicy().GetSocket(); socket != "" {
		policyClient, err := ratelimit.Dial(socket, config.GetPolicy().GetTimeout().AsDuration(), logger)
		if err != nil {
			return err
		}

		defer func() {
			if err := policyClient.Close(); err != nil {
				runErr = errors.Join(runErr, fmt.Errorf("close policy client: %w", err))
			}
		}()
		rateLimiter = policyClient
	}

	var report accessLogSink
	if socket := config.GetAls().GetSocket(); socket != "" {
		reporter, err := newAccessLogReporter(ctx, socket, logger)
		if err != nil {
			return err
		}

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

	httpServer, closeIdle := newServer(serverOptions{
		listener:            listener,
		xds:                 xdsClient,
		egressSocket:        config.GetEnvoy().GetEgressSocket(),
		maxRequestBodyBytes: config.GetServer().GetMaxRequestBodyBytes(),
		logger:              logger,
		reporter:            report,
		rateLimiter:         rateLimiter,
	})
	defer closeIdle()

	app := newApp(ctx, config.GetServer().GetShutdownTimeout().AsDuration(), httpServer, logger)
	if err := runApp(ctx, app, xdsClient); err != nil {
		return fmt.Errorf("run AI Proxy: %w", err)
	}

	return nil
}

// newServer 将专用 Envoy 出站 Client、模型代理与 MCP 代理装配到 Kratos HTTP Server。
// 调用方拥有 Listener 与 xds.Client，并在排空 Server 后调用返回的清理函数释放出口空闲连接。
func newServer(opts serverOptions) (*kratoshttp.Server, func()) {
	client := newEnvoyClient(opts.egressSocket)
	modelProxy := model.New(model.Options{
		XDS:          opts.xds,
		Client:       client,
		MaxBodyBytes: opts.maxRequestBodyBytes,
		Logger:       opts.logger,
		Reporter:     opts.reporter,
		RateLimiter:  opts.rateLimiter,
	})
	mcpProxy := mcp.New(mcp.Options{
		XDS:          opts.xds,
		Client:       client,
		MaxBodyBytes: opts.maxRequestBodyBytes,
		Logger:       opts.logger,
		Reporter:     opts.reporter,
		RateLimiter:  opts.rateLimiter,
	})
	httpServer := newHTTPServer(opts.listener, modelProxy, mcpProxy)

	return httpServer, client.CloseIdleConnections
}

func newApp(ctx context.Context, stopTimeout time.Duration, httpServer *kratoshttp.Server, logger *slog.Logger) *kratos.App {
	return kratos.New(
		kratos.Context(ctx),
		kratos.Name(componentName),
		kratos.Version(version.Get().String()),
		kratos.Logger(logger),
		kratos.StopTimeout(stopTimeout),
		kratos.Server(httpServer),
	)
}

func runApp(ctx context.Context, app *kratos.App, xdsClient *xds.Client) error {
	// 正常信号退出时，ADS 订阅活到 HTTP 排空结束；其生命周期仍由本次运行拥有。
	// WithoutCancel 只解除父取消，下面的显式取消与等待覆盖 App 的正常和失败返回。
	watchCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	defer cancel()
	done := make(chan error, 1)
	go func() {
		err := xdsClient.Run(watchCtx)
		if err != nil && !errors.Is(err, context.Canceled) {
			err = errors.Join(err, app.Stop())
		}

		done <- err
	}()

	appErr := app.Run()
	cancel()
	xdsErr := <-done
	if errors.Is(xdsErr, context.Canceled) {
		xdsErr = nil
	}

	return errors.Join(appErr, xdsErr)
}
