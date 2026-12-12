package server

import (
	"net/http"

	kratosmiddleware "github.com/go-kratos/kratos/v3/middleware"
	kratosgrpc "github.com/go-kratos/kratos/v3/transport/grpc"
	kratoshttp "github.com/go-kratos/kratos/v3/transport/http"

	adminv1 "github.com/lgc202/ingate/api/admin/v1"
	"github.com/lgc202/ingate/internal/adminapi/conf"
	"github.com/lgc202/ingate/internal/adminapi/handler"
)

// Handlers 保存 Admin API 需要注册的业务 Handler。
type Handlers struct {
	AccessLog   *handler.AccessLogHandler
	Gateway     *handler.GatewayHandler
	HTTPRoute   *handler.HTTPRouteHandler
	Backend     *handler.BackendHandler
	AIBackend   *handler.AIBackendHandler
	ModelRoute  *handler.ModelRouteHandler
	MCPBackend  *handler.MCPBackendHandler
	MCPRoute    *handler.MCPRouteHandler
	Account     *handler.AccountHandler
	Namespace   *handler.NamespaceHandler
	Credential  *handler.CredentialHandler
	Consumer    *handler.ConsumerHandler
	ConsumerKey *handler.ConsumerKeyHandler
}

// New 构造并注册 Admin API 的入站 HTTP 与 gRPC 服务，但不开始监听端口。
func New(
	config *conf.Server,
	handlers Handlers,
	chain MiddlewareChain,
) (*kratoshttp.Server, *kratosgrpc.Server) {
	httpServer := newHTTP(config.GetHttp(), chain.middlewares...)
	grpcServer := newGRPC(config.GetGrpc(), chain.middlewares...)

	adminv1.RegisterAccountServiceHTTPServer(httpServer, handlers.Account)
	adminv1.RegisterAccountServiceServer(grpcServer, handlers.Account)

	adminv1.RegisterNamespaceServiceHTTPServer(httpServer, handlers.Namespace)
	adminv1.RegisterNamespaceServiceServer(grpcServer, handlers.Namespace)

	adminv1.RegisterGatewayServiceHTTPServer(httpServer, handlers.Gateway)
	adminv1.RegisterGatewayServiceServer(grpcServer, handlers.Gateway)

	adminv1.RegisterHTTPRouteServiceHTTPServer(httpServer, handlers.HTTPRoute)
	adminv1.RegisterHTTPRouteServiceServer(grpcServer, handlers.HTTPRoute)

	adminv1.RegisterBackendServiceHTTPServer(httpServer, handlers.Backend)
	adminv1.RegisterBackendServiceServer(grpcServer, handlers.Backend)

	adminv1.RegisterAIBackendServiceHTTPServer(httpServer, handlers.AIBackend)
	adminv1.RegisterAIBackendServiceServer(grpcServer, handlers.AIBackend)

	adminv1.RegisterModelRouteServiceHTTPServer(httpServer, handlers.ModelRoute)
	adminv1.RegisterModelRouteServiceServer(grpcServer, handlers.ModelRoute)

	adminv1.RegisterMCPBackendServiceHTTPServer(httpServer, handlers.MCPBackend)
	adminv1.RegisterMCPBackendServiceServer(grpcServer, handlers.MCPBackend)

	adminv1.RegisterMCPRouteServiceHTTPServer(httpServer, handlers.MCPRoute)
	adminv1.RegisterMCPRouteServiceServer(grpcServer, handlers.MCPRoute)

	adminv1.RegisterCredentialServiceHTTPServer(httpServer, handlers.Credential)
	adminv1.RegisterCredentialServiceServer(grpcServer, handlers.Credential)

	adminv1.RegisterConsumerServiceHTTPServer(httpServer, handlers.Consumer)
	adminv1.RegisterConsumerServiceServer(grpcServer, handlers.Consumer)

	adminv1.RegisterConsumerKeyServiceHTTPServer(httpServer, handlers.ConsumerKey)
	adminv1.RegisterConsumerKeyServiceServer(grpcServer, handlers.ConsumerKey)

	adminv1.RegisterAccessLogServiceHTTPServer(httpServer, handlers.AccessLog)
	adminv1.RegisterAccessLogServiceServer(grpcServer, handlers.AccessLog)

	return httpServer, grpcServer
}

func newHTTP(config *conf.Server_HTTP, middlewares ...kratosmiddleware.Middleware) *kratoshttp.Server {
	return kratoshttp.NewServer(
		kratoshttp.Network(config.GetNetwork()),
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

func newGRPC(config *conf.Server_GRPC, middlewares ...kratosmiddleware.Middleware) *kratosgrpc.Server {
	return kratosgrpc.NewServer(
		kratosgrpc.Network(config.GetNetwork()),
		kratosgrpc.Address(config.GetAddr()),
		kratosgrpc.Timeout(config.GetTimeout().AsDuration()),
		kratosgrpc.Middleware(middlewares...),
	)
}
