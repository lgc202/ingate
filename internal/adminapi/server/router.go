package server

import (
	"log/slog"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/lgc202/ingate/internal/adminapi/api"
	"github.com/lgc202/ingate/internal/adminapi/handler"
	"github.com/lgc202/ingate/internal/adminapi/middleware"
	"github.com/lgc202/ingate/internal/adminapi/service"
	ginxmw "github.com/lgc202/ingate/internal/pkg/ginx/middleware"
)

func init() {
	gin.SetMode(gin.ReleaseMode)
}

// newRouter 构造并注册全部 Admin API HTTP 路由与中间件链。
func newRouter(services *service.Set, timeout time.Duration, logger *slog.Logger) *gin.Engine {
	r := gin.New()
	r.RedirectTrailingSlash = false
	r.RedirectFixedPath = false
	r.HandleMethodNotAllowed = false
	// 显式返回 404，不回退到 http.DefaultServeMux，避免导入 pprof 后从业务端口意外暴露。
	r.NoRoute(func(c *gin.Context) {
		c.Status(http.StatusNotFound)
	})
	r.Use(
		ginxmw.Logger(logger),
		ginxmw.Recovery(logger),
		ginxmw.Timeout(timeout),
		ginxmw.MaxBodySize(ginxmw.DefaultMaxBodyBytes),
		ginxmw.RequireJSON(),
	)

	r.GET("/healthz", func(c *gin.Context) {
		c.JSON(http.StatusOK, api.HealthResponse{Status: "ok"})
	})

	account := handler.NewAccount(services.Account)

	v1 := r.Group("/api/admin/v1", middleware.CSRF())
	account.RegisterPublicRoutes(v1)

	authed := v1.Group("", middleware.RequireSession(services.Account))
	account.RegisterRoutes(authed)
	handler.NewNamespace(services.Namespace).RegisterRoutes(authed)

	ns := authed.Group("/namespaces/:namespace", middleware.RequireNamespace())
	handler.NewGateway(services.Gateway).RegisterRoutes(ns)
	handler.NewBackend(services.Backend).RegisterRoutes(ns)
	handler.NewHTTPRoute(services.HTTPRoute).RegisterRoutes(ns)
	handler.NewAIBackend(services.AIBackend).RegisterRoutes(ns)
	handler.NewModelRoute(services.ModelRoute).RegisterRoutes(ns)
	handler.NewMCPBackend(services.MCPBackend).RegisterRoutes(ns)
	handler.NewMCPRoute(services.MCPRoute).RegisterRoutes(ns)
	handler.NewConsumer(services.Consumer).RegisterRoutes(ns)
	handler.NewConsumerKey(services.ConsumerKey).RegisterRoutes(ns)
	handler.NewCredential(services.Credential).RegisterRoutes(ns)
	handler.NewAccessLog(services.AccessLog).RegisterRoutes(ns)

	return r
}
