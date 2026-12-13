// Package handler 实现 Admin API 的 Protobuf HTTP/gRPC 接口适配，不包含业务规则或存储访问。
package handler

import (
	kratosgrpc "github.com/go-kratos/kratos/v3/transport/grpc"
	kratoshttp "github.com/go-kratos/kratos/v3/transport/http"

	adminv1 "github.com/lgc202/ingate/api/admin/v1"
	"github.com/lgc202/ingate/internal/adminapi/service"
)

// Register 将全部 Admin API 资源处理器显式注册到 HTTP 与 gRPC 服务。
func Register(httpServer *kratoshttp.Server, grpcServer *kratosgrpc.Server, services *service.Set) {
	account := &accountHandler{service: services.Account}
	adminv1.RegisterAccountServiceHTTPServer(httpServer, account)
	adminv1.RegisterAccountServiceServer(grpcServer, account)

	namespace := &namespaceHandler{service: services.Namespace}
	adminv1.RegisterNamespaceServiceHTTPServer(httpServer, namespace)
	adminv1.RegisterNamespaceServiceServer(grpcServer, namespace)

	gateway := &gatewayHandler{service: services.Gateway}
	adminv1.RegisterGatewayServiceHTTPServer(httpServer, gateway)
	adminv1.RegisterGatewayServiceServer(grpcServer, gateway)

	httpRoute := &httpRouteHandler{service: services.HTTPRoute}
	adminv1.RegisterHTTPRouteServiceHTTPServer(httpServer, httpRoute)
	adminv1.RegisterHTTPRouteServiceServer(grpcServer, httpRoute)

	backend := &backendHandler{service: services.Backend}
	adminv1.RegisterBackendServiceHTTPServer(httpServer, backend)
	adminv1.RegisterBackendServiceServer(grpcServer, backend)

	aiBackend := &aiBackendHandler{service: services.AIBackend}
	adminv1.RegisterAIBackendServiceHTTPServer(httpServer, aiBackend)
	adminv1.RegisterAIBackendServiceServer(grpcServer, aiBackend)

	modelRoute := &modelRouteHandler{service: services.ModelRoute}
	adminv1.RegisterModelRouteServiceHTTPServer(httpServer, modelRoute)
	adminv1.RegisterModelRouteServiceServer(grpcServer, modelRoute)

	mcpBackend := &mcpBackendHandler{service: services.MCPBackend}
	adminv1.RegisterMCPBackendServiceHTTPServer(httpServer, mcpBackend)
	adminv1.RegisterMCPBackendServiceServer(grpcServer, mcpBackend)

	mcpRoute := &mcpRouteHandler{service: services.MCPRoute}
	adminv1.RegisterMCPRouteServiceHTTPServer(httpServer, mcpRoute)
	adminv1.RegisterMCPRouteServiceServer(grpcServer, mcpRoute)

	credential := &credentialHandler{service: services.Credential}
	adminv1.RegisterCredentialServiceHTTPServer(httpServer, credential)
	adminv1.RegisterCredentialServiceServer(grpcServer, credential)

	consumer := &consumerHandler{service: services.Consumer}
	adminv1.RegisterConsumerServiceHTTPServer(httpServer, consumer)
	adminv1.RegisterConsumerServiceServer(grpcServer, consumer)

	consumerKey := &consumerKeyHandler{service: services.ConsumerKey}
	adminv1.RegisterConsumerKeyServiceHTTPServer(httpServer, consumerKey)
	adminv1.RegisterConsumerKeyServiceServer(grpcServer, consumerKey)

	accessLog := &accessLogHandler{service: services.AccessLog}
	adminv1.RegisterAccessLogServiceHTTPServer(httpServer, accessLog)
	adminv1.RegisterAccessLogServiceServer(grpcServer, accessLog)
}
