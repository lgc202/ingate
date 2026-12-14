// Package server 实现 Admin API 的 HTTP 传输基础设施、中间件链、编解码与浏览器会话边界。
package server

import (
	"log/slog"
	"net/http"

	kratosmiddleware "github.com/go-kratos/kratos/v3/middleware"
	kratoshttp "github.com/go-kratos/kratos/v3/transport/http"

	"github.com/lgc202/ingate/internal/adminapi/conf"
	"github.com/lgc202/ingate/internal/adminapi/handler"
	"github.com/lgc202/ingate/internal/adminapi/service"
)

// New 构造并注册全部 Admin API 的 HTTP 服务，但不开始监听端口。
func New(
	config *conf.Server,
	services *service.Set,
	logger *slog.Logger,
) *kratoshttp.Server {
	middlewares := newMiddlewareChain(logger, requireSession(services.Account))
	httpServer := newHTTP(config.GetHttp(), middlewares...)
	handler.Register(httpServer, services)

	return httpServer
}

func newHTTP(config *conf.Server_HTTP, middlewares ...kratosmiddleware.Middleware) *kratoshttp.Server {
	return kratoshttp.NewServer(
		kratoshttp.Network("tcp"),
		kratoshttp.Address(config.GetAddr()),
		kratoshttp.Timeout(config.GetTimeout().AsDuration()),
		kratoshttp.Middleware(middlewares...),
		kratoshttp.Filter(browserSession),
		kratoshttp.RequestDecoder(decodeHTTPRequest),
		kratoshttp.ResponseEncoder(encodeBrowserResponse(encodeHTTPResponse)),
		kratoshttp.ErrorEncoder(encodeHTTPError),
		// 不回退到全局 DefaultServeMux，避免导入 pprof 后从业务端口意外暴露。
		kratoshttp.NotFoundHandler(http.NotFoundHandler()),
		kratoshttp.MethodNotAllowedHandler(nil),
	)
}
