// Package server 负责控制面 Admin API 的 HTTP（及未来 gRPC）传输装配、路由挂载与静态 Console 托管。
package server

import (
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/lgc202/ingate/internal/controlplane/admin/api"
	"github.com/lgc202/ingate/internal/controlplane/admin/server/handler"
	"github.com/lgc202/ingate/internal/controlplane/admin/server/middleware"
	"github.com/lgc202/ingate/internal/controlplane/admin/service"
	ginxmw "github.com/lgc202/ingate/internal/pkg/ginx/middleware"
)

// HTTPOptions 配置控制面 HTTP 路由、请求超时与可选内嵌静态控制台目录。
type HTTPOptions struct {
	Address        string
	ReadTimeout    time.Duration
	WriteTimeout   time.Duration
	IdleTimeout    time.Duration
	RequestTimeout time.Duration
	ConsoleDir     string
	ReadinessCheck func() error
	Logger         *slog.Logger
}

func init() {
	gin.SetMode(gin.ReleaseMode)
}

// NewRouter 构造并注册控制面全部 Admin API HTTP 路由、探针与可选静态控制台托管。
func NewRouter(services *service.Set, opts HTTPOptions) *gin.Engine {
	logger := opts.Logger
	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}

	reqTimeout := opts.RequestTimeout
	if reqTimeout <= 0 {
		reqTimeout = 15 * time.Second
	}

	r := gin.New()
	r.RedirectTrailingSlash = false
	r.RedirectFixedPath = false
	r.HandleMethodNotAllowed = false
	r.Use(
		ginxmw.Logger(logger),
		ginxmw.Recovery(logger),
		ginxmw.Timeout(reqTimeout),
		ginxmw.MaxBodySize(ginxmw.DefaultMaxBodyBytes),
	)

	r.GET("/healthz", func(c *gin.Context) {
		c.JSON(http.StatusOK, api.HealthResponse{Status: "ok"})
	})
	r.GET("/readyz", func(c *gin.Context) {
		if opts.ReadinessCheck != nil {
			if err := opts.ReadinessCheck(); err != nil {
				c.JSON(http.StatusServiceUnavailable, gin.H{"status": "not_ready", "error": err.Error()})
				return
			}
		}

		c.JSON(http.StatusOK, api.HealthResponse{Status: "ok"})
	})

	if services != nil {
		account := handler.NewAccount(services.Account)
		v1 := r.Group("/api/admin/v1", ginxmw.RequireJSON(), middleware.CSRF())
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
		handler.NewAccountRule(services.AccountRule).RegisterRoutes(ns)
		handler.NewSecurity(services.Security).RegisterRoutes(ns)
		handler.NewModelPricing(services.ModelPricing).RegisterRoutes(ns)
		handler.NewBudgetPolicy(services.BudgetPolicy, services.FinOps).RegisterRoutes(ns)
	}

	mountConsoleStatic(r, opts.ConsoleDir)

	return r
}

func mountConsoleStatic(r *gin.Engine, consoleDir string) {
	if consoleDir == "" {
		r.NoRoute(func(c *gin.Context) {
			c.Status(http.StatusNotFound)
		})

		return
	}

	absDir, err := filepath.Abs(consoleDir)
	if err != nil {
		r.NoRoute(func(c *gin.Context) {
			c.Status(http.StatusNotFound)
		})

		return
	}

	indexFile := filepath.Join(absDir, "index.html")
	r.NoRoute(func(c *gin.Context) {
		if strings.HasPrefix(c.Request.URL.Path, "/api/") {
			c.Status(http.StatusNotFound)
			return
		}

		if c.Request.Method != http.MethodGet && c.Request.Method != http.MethodHead {
			c.Status(http.StatusNotFound)
			return
		}

		cleaned := filepath.Clean(strings.TrimPrefix(c.Request.URL.Path, "/"))
		target := filepath.Join(absDir, cleaned)
		if strings.HasPrefix(target, absDir+string(filepath.Separator)) {
			if info, err := os.Stat(target); err == nil && !info.IsDir() {
				c.File(target)
				return
			}
		}

		if _, err := os.Stat(indexFile); err == nil {
			c.File(indexFile)
			return
		}

		c.Status(http.StatusNotFound)
	})
}
