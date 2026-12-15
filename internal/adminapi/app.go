// Package adminapi 组装对外的 HTTP 管理接口及其依赖。
//
// 启动与请求链路：
//
//	Run() [app.go] -> loadConfig() -> Open API Server / PostgreSQL / Redis / (ClickHouse)
//	  └─ store.NewSet() -> service.NewSet() -> Bootstrap admin -> pkg/server.Run(server.NewHTTPServer())
//	       ├─ ginx/middleware [Logger / Recovery / Timeout / MaxBodySize / RequireJSON]
//	       └─ middleware [CSRF / RequireSession / RequireNamespace]
//	            └─ handler [api Request/Response DTOs + ginx/core]
//	                 └─ service [CRUD / Account / Credential / ConsumerKey / Upstream / AccessLog]
//	                      ├─ store [API Server / PostgreSQL / Redis / ClickHouse]
//	                      └─ discovery [Outbound OpenAI / MCP discovery]
package adminapi

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/lgc202/ingate/internal/adminapi/server"
	"github.com/lgc202/ingate/internal/adminapi/service"
	"github.com/lgc202/ingate/internal/adminapi/store"
	"github.com/lgc202/ingate/internal/pkg/apiclient"
	"github.com/lgc202/ingate/internal/pkg/db/clickhouse"
	"github.com/lgc202/ingate/internal/pkg/db/postgres"
	logconfig "github.com/lgc202/ingate/internal/pkg/log"
	redisclient "github.com/lgc202/ingate/internal/pkg/redis"
	pkgserver "github.com/lgc202/ingate/internal/pkg/server"
)

const (
	componentName         = "ingate-admin-api"
	clickHousePingTimeout = 5 * time.Second
)

// Run 组装并运行 Admin API，直到 Context 取消或服务退出。
func Run(ctx context.Context, configFile string) (runErr error) {
	config, err := loadConfig(configFile)
	if err != nil {
		return fmt.Errorf("load Admin API config: %w", err)
	}

	logger, closeLog, err := logconfig.New(config.GetLog())
	if err != nil {
		return fmt.Errorf("initialize Admin API log: %w", err)
	}

	defer func() {
		if err := closeLog(); err != nil {
			runErr = errors.Join(runErr, fmt.Errorf("close Admin API log: %w", err))
		}
	}()
	logger = logger.With("service", componentName)

	// kubeconfig 的本地错误必须先于建库连接和初始化管理员被发现。
	apiServer, err := apiclient.New(config.GetApiServer().GetKubeconfig(), componentName)
	if err != nil {
		return fmt.Errorf("create API server client: %w", err)
	}

	pool, err := postgres.Open(ctx, config.GetPostgres())
	if err != nil {
		return fmt.Errorf("open PostgreSQL store: %w", err)
	}

	defer pool.Close()

	// 初始化不访问数据库；启动前可用性由组件以独立期限确认。
	pgPingCtx, cancelPGPing := context.WithTimeout(ctx, config.GetPostgres().GetPingTimeout().AsDuration())
	defer cancelPGPing()
	if err := pool.Ping(pgPingCtx); err != nil {
		return fmt.Errorf("verify PostgreSQL connection: %w", err)
	}

	redisClient, err := redisclient.New(config.GetRedis())
	if err != nil {
		return fmt.Errorf("open session store: %w", err)
	}

	defer func() {
		if err := redisClient.Close(); err != nil {
			runErr = errors.Join(runErr, fmt.Errorf("close session store: %w", err))
		}
	}()

	redisPingCtx, cancelRedisPing := context.WithTimeout(ctx, config.GetRedis().GetPingTimeout().AsDuration())
	defer cancelRedisPing()
	if err := redisClient.Ping(redisPingCtx).Err(); err != nil {
		return fmt.Errorf("open session store: ping Redis: %w", err)
	}

	var accessLogReader store.AccessLogReader
	if logConfig := config.GetClickhouse(); logConfig != nil {
		logDB, err := clickhouse.Open(logConfig)
		if err != nil {
			return fmt.Errorf("open access log reader: %w", err)
		}

		defer func() {
			if err := logDB.Close(); err != nil {
				runErr = errors.Join(runErr, fmt.Errorf("close access log reader: %w", err))
			}
		}()

		chPingTimeout := clickHousePingTimeout
		if timeout := logConfig.GetPingTimeout().AsDuration(); timeout > 0 {
			chPingTimeout = timeout
		}

		chPingCtx, cancelCHPing := context.WithTimeout(ctx, chPingTimeout)
		defer cancelCHPing()
		if err := logDB.Ping(chPingCtx); err != nil {
			return fmt.Errorf("verify ClickHouse connection: %w", err)
		}

		accessLogReader = clickhouse.NewReader(logDB)
	}

	stores := store.NewSet(store.SetDeps{
		Gateway:   apiServer.Gateway,
		Core:      apiServer.Core,
		Metadata:  apiServer.Metadata,
		DB:        postgres.Pool(pool),
		Redis:     redisClient,
		AccessLog: accessLogReader,
	})
	services := service.NewSet(stores)
	if err := services.Account.Bootstrap(ctx); err != nil {
		return fmt.Errorf("bootstrap initial admin: %w", err)
	}

	httpServer := server.NewHTTPServer(config.GetServer().GetHttp(), services, logger)
	if err := pkgserver.Run(ctx, httpServer); err != nil {
		return fmt.Errorf("run Admin API: %w", err)
	}

	return nil
}
