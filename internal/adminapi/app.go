// Package adminapi 组装对外的 HTTP 和 gRPC 管理接口及其依赖。
//
// 启动与请求链路：
//
//	Run() [app.go] -> loadConfig() -> Open API Server / MySQL / Redis / (ClickHouse)
//	  └─ store.NewSet() -> service.NewSet() -> Bootstrap admin -> server.New() [HTTP + gRPC]
//	       └─ server [Logging / SanitizeErrors / Recovery / Auth / Validate / Codec / Browser]
//	            └─ handler [Protobuf HTTP/gRPC adapters]
//	                 └─ service [CRUD / Account / Credential / ConsumerKey / Upstream / AccessLog]
//	                      ├─ store [API Server / MySQL / Redis / ClickHouse]
//	                      └─ discovery [Outbound OpenAI / MCP discovery]
package adminapi

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/go-kratos/kratos/v3"

	"github.com/lgc202/ingate/internal/adminapi/conf"
	"github.com/lgc202/ingate/internal/adminapi/server"
	"github.com/lgc202/ingate/internal/adminapi/service"
	"github.com/lgc202/ingate/internal/adminapi/store"
	"github.com/lgc202/ingate/internal/pkg/accesslog/clickhouse"
	pkgconf "github.com/lgc202/ingate/internal/pkg/conf"
	logconfig "github.com/lgc202/ingate/internal/pkg/log"
	mysqlclient "github.com/lgc202/ingate/internal/pkg/mysql"
	mysqlstore "github.com/lgc202/ingate/internal/pkg/projection/mysql"
	redisclient "github.com/lgc202/ingate/internal/pkg/redis"
	"github.com/lgc202/ingate/internal/pkg/version"
)

const (
	componentName = "ingate-admin-api"
	// shutdownTimeout 限制 HTTP/gRPC 排空等待，避免退出被长请求无限拖住。
	shutdownTimeout = 10 * time.Second
)

// Run 组装并运行 Admin API，直到 Context 取消或服务退出。
func Run(ctx context.Context, configFile string) (runErr error) {
	config, err := loadConfig(configFile)
	if err != nil {
		return fmt.Errorf("load Admin API config: %w", err)
	}

	logger, closeLog, err := logconfig.New(pkgconf.ToLogConfig(config.GetLog()))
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
	apiServer, err := store.NewAPIServer(config.GetApiServer().GetKubeconfig())
	if err != nil {
		return fmt.Errorf("create API server store: %w", err)
	}

	db, err := mysqlclient.Open(pkgconf.ToMySQLConfig(config.GetMysql()))
	if err != nil {
		return fmt.Errorf("open MySQL store: %w", err)
	}

	sqlDB, err := db.DB()
	if err != nil {
		return fmt.Errorf("get MySQL connection pool: %w", err)
	}

	defer func() {
		if err := sqlDB.Close(); err != nil {
			runErr = errors.Join(runErr, fmt.Errorf("close MySQL store: %w", err))
		}
	}()

	// 初始化不访问数据库；启动前可用性由组件以独立期限确认。
	mysqlPingCtx, cancelMySQLPing := context.WithTimeout(ctx, config.GetMysql().GetPingTimeout().AsDuration())
	defer cancelMySQLPing()
	if err := sqlDB.PingContext(mysqlPingCtx); err != nil {
		return fmt.Errorf("verify MySQL connection: %w", err)
	}

	redisClient, err := redisclient.New(pkgconf.ToRedisConfig(config.GetRedis()))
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
		accessLogReader = clickhouse.NewReader(logDB)
	}

	stores := store.NewSet(store.SetDeps{
		Gateway:    apiServer.Gateway(),
		Core:       apiServer.Core(),
		Metadata:   apiServer.Metadata(),
		DB:         db,
		Projected:  mysqlstore.New(db),
		Redis:      redisClient,
		AccessLogs: accessLogReader,
	})
	services := service.NewSet(stores)
	if err := services.Account.Bootstrap(ctx); err != nil {
		return fmt.Errorf("bootstrap initial admin: %w", err)
	}

	app := newApp(ctx, config, services, logger)
	if err := app.Run(); err != nil {
		return fmt.Errorf("run Admin API: %w", err)
	}

	return nil
}

func newApp(ctx context.Context, config *conf.Bootstrap, services *service.Set, logger *slog.Logger) *kratos.App {
	httpServer, grpcServer := server.New(config.GetServer(), services, logger)

	return kratos.New(
		kratos.Context(ctx),
		kratos.Name(componentName),
		kratos.Version(version.Get().String()),
		kratos.Logger(logger),
		kratos.StopTimeout(shutdownTimeout),
		kratos.Server(httpServer, grpcServer),
	)
}
