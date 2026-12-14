// Package handler 实现 Admin API 的 Protobuf HTTP 接口适配，不包含业务规则或存储访问。
package handler

import (
	kratoshttp "github.com/go-kratos/kratos/v3/transport/http"

	adminv1 "github.com/lgc202/ingate/api/admin/v1"
	"github.com/lgc202/ingate/internal/adminapi/service"
)

// Register 将全部 Admin API 资源处理器显式注册到 HTTP 服务。
func Register(httpServer *kratoshttp.Server, services *service.Set) {
	adminv1.RegisterAccountServiceHTTPServer(httpServer, &accountHandler{service: services.Account})
	adminv1.RegisterNamespaceServiceHTTPServer(httpServer, &namespaceHandler{service: services.Namespace})
	adminv1.RegisterGatewayServiceHTTPServer(httpServer, &gatewayHandler{service: services.Gateway})
	adminv1.RegisterHTTPRouteServiceHTTPServer(httpServer, &httpRouteHandler{service: services.HTTPRoute})
	adminv1.RegisterBackendServiceHTTPServer(httpServer, &backendHandler{service: services.Backend})
	adminv1.RegisterAIBackendServiceHTTPServer(httpServer, &aiBackendHandler{service: services.AIBackend})
	adminv1.RegisterModelRouteServiceHTTPServer(httpServer, &modelRouteHandler{service: services.ModelRoute})
	adminv1.RegisterMCPBackendServiceHTTPServer(httpServer, &mcpBackendHandler{service: services.MCPBackend})
	adminv1.RegisterMCPRouteServiceHTTPServer(httpServer, &mcpRouteHandler{service: services.MCPRoute})
	adminv1.RegisterCredentialServiceHTTPServer(httpServer, &credentialHandler{service: services.Credential})
	adminv1.RegisterConsumerServiceHTTPServer(httpServer, &consumerHandler{service: services.Consumer})
	adminv1.RegisterConsumerKeyServiceHTTPServer(httpServer, &consumerKeyHandler{service: services.ConsumerKey})
	adminv1.RegisterAccessLogServiceHTTPServer(httpServer, &accessLogHandler{service: services.AccessLog})
}
