// Package ai 装配数据面 AI/MCP 推理角色（监听 ai.sock，通过 egress.sock 回 Envoy，经 bridge 调 edge）。
package ai

import (
	"fmt"
	"log/slog"
	"net/http"

	"github.com/lgc202/ingate/internal/dataplane/ai/model"
	"github.com/lgc202/ingate/internal/pkg/gateway"
	"github.com/lgc202/ingate/internal/pkg/serve"
)

// ServerOptions 配置 ai.sock 入口 HTTP/H2C 服务端。
type ServerOptions struct {
	SocketPath      string
	AllowedPeerUIDs []uint32
	ModelProxy      http.Handler
	MCPProxy        http.Handler
	Logger          *slog.Logger
}

// NewServer 在 ai.sock 上创建挂载模型代理与 MCP 代理的 UDS HTTP/H2C Server。
func NewServer(opts ServerOptions) (*serve.HTTPServer, error) {
	var unixOpts []serve.UnixOption
	if len(opts.AllowedPeerUIDs) > 0 {
		unixOpts = append(unixOpts, serve.WithAllowedPeerUIDs(opts.AllowedPeerUIDs...))
	}

	listener, err := serve.ListenUnix(opts.SocketPath, unixOpts...)
	if err != nil {
		return nil, fmt.Errorf("listen ai socket %q: %w", opts.SocketPath, err)
	}

	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		values := r.Header.Values(gateway.EntryProtocolHeader)
		if len(values) == 1 {
			switch values[0] {
			case "model":
				opts.ModelProxy.ServeHTTP(w, r)
				return
			case "mcp":
				opts.MCPProxy.ServeHTTP(w, r)
				return
			}
		}

		model.WriteError(w, http.StatusBadRequest, "INVALID_ENTRY_PROTOCOL", "invalid AI proxy entry protocol")
	})

	return serve.NewHTTPServer(serve.HTTPConfig{
		Name:     "ai HTTP/H2C server",
		Listener: listener,
		H2C:      true,
		Logger:   opts.Logger,
	}, handler), nil
}
