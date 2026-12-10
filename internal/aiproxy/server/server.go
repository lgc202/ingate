// Package server 注册 AI Proxy 的原生 HTTP 路由、Unix 入口适配及错误处理，不构造业务依赖。
package server

import (
	"log/slog"
	"net"
	"net/http"

	kratoshttp "github.com/go-kratos/kratos/v3/transport/http"

	alsv1 "github.com/lgc202/ingate/api/als/v1"
	"github.com/lgc202/ingate/internal/aiproxy/errno"
	"github.com/lgc202/ingate/internal/aiproxy/handler"
	"github.com/lgc202/ingate/internal/pkg/aidataplane"
)

// AccessLogReporter 接收模型与 MCP 日志，并统计缺少公网请求标识而无法关联的记录。
type AccessLogReporter interface {
	Begin() bool
	End()
	Enqueue(*alsv1.ModelLog)
	EnqueueMCP(*alsv1.MCPLog)
	SkipMissingIdentity()
}

// Handlers 保存 AI Proxy 的入站处理器与可选日志上报端。
type Handlers struct {
	ModelProxy *handler.ModelProxyHandler
	MCPProxy   *handler.MCPProxyHandler
	AccessLogs AccessLogReporter
}

type modelRoute struct {
	path   string
	method string
	handle kratoshttp.HandlerFunc
	report AccessLogReporter
}

// New registers the two protocol routers behind one protected Unix listener.
func New(listener net.Listener, handlers Handlers, logger *slog.Logger) *kratoshttp.Server {
	mcp := kratoshttp.NewServer(
		kratoshttp.StrictSlash(false),
		kratoshttp.Timeout(0),
		kratoshttp.ErrorEncoder(encodeMCPError),
	)
	mcp.Route("/").Handle("*", "/{path:.*}", handlers.MCPProxy.Forward)
	mcpEntry := trustedEntry(errno.ErrInvalidMCPEntry, encodeMCPError)(mcp)

	modelRoutes := []modelRoute{
		{path: aidataplane.ModelChatCompletionsPath, method: http.MethodPost, handle: handlers.ModelProxy.ChatCompletion, report: handlers.AccessLogs},
		{path: aidataplane.ModelResponsesPath, method: http.MethodPost, handle: handlers.ModelProxy.CreateResponse, report: handlers.AccessLogs},
		{path: aidataplane.ModelListPath, method: http.MethodGet, handle: handlers.ModelProxy.ListModels},
	}
	allowed := make(map[string]string, len(modelRoutes))
	for _, route := range modelRoutes {
		allowed[route.path] = route.method
	}

	server := newHTTP(listener,
		kratoshttp.Filter(dispatchProtocol(mcpRequestLogging(logger, mcpEntry, handlers.AccessLogs))),
		kratoshttp.NotFoundHandler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			encodeModelError(w, r, errno.ErrModelOperationNotFound)
		})),
		kratoshttp.MethodNotAllowedHandler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Allow", allowed[r.URL.Path])
			encodeModelError(w, r, errno.ErrModelMethodNotAllowed)
		})),
	)
	routes := server.Route("/")
	for _, route := range modelRoutes {
		routes.Handle(route.method, route.path, route.handle, func(next http.Handler) http.Handler {
			model := trustedEntry(errno.ErrInvalidModelEntry, encodeModelError)(next)

			return modelRequestLogging(logger, route.path, model, route.report)
		})
	}

	return server
}

func dispatchProtocol(mcp http.Handler) kratoshttp.FilterFunc {
	return func(model http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			values := r.Header.Values(aidataplane.EntryProtocolHeader)
			if len(values) == 1 {
				switch values[0] {
				case "mcp":
					mcp.ServeHTTP(w, r)
					return
				case "model":
					model.ServeHTTP(w, r)
					return
				}
			}

			encodeModelError(w, r, errno.ErrInvalidEntryProtocol)
		})
	}
}

func encodeMCPError(w http.ResponseWriter, r *http.Request, err error) {
	handler.WriteMCPTransportError(r.Context(), w, err, nil)
}
