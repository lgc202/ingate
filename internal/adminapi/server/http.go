// Package server 负责构建 Admin API 的传输层服务（当前为 HTTP，后续扩展 gRPC 同样归属此包）。
package server

import (
	"log/slog"

	"github.com/lgc202/ingate/internal/adminapi/conf"
	"github.com/lgc202/ingate/internal/adminapi/service"
	pkgserver "github.com/lgc202/ingate/internal/pkg/server"
)

// NewHTTPServer 按配置装配 Gin 路由与通用 HTTPServer，但不开始监听端口。
func NewHTTPServer(cfg *conf.Server_HTTP, services *service.Set, logger *slog.Logger) *pkgserver.HTTPServer {
	return pkgserver.NewHTTPServer(pkgserver.HTTPConfig{
		Name:   "Admin API HTTP server",
		Addr:   cfg.GetAddr(),
		Logger: logger,
	}, newRouter(services, cfg.GetTimeout().AsDuration(), logger))
}
