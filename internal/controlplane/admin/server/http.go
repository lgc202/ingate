package server

import (
	"github.com/lgc202/ingate/internal/controlplane/admin/service"
	"github.com/lgc202/ingate/internal/pkg/serve"
)

// NewHTTP 构造控制面 Admin API 与可选控制台静态托管的 HTTP Runner。
func NewHTTP(services *service.Set, opts HTTPOptions) *serve.HTTPServer {
	router := NewRouter(services, opts)

	return serve.NewHTTPServer(serve.HTTPConfig{
		Name:   "control-plane HTTP server",
		Addr:   opts.Address,
		Logger: opts.Logger,
	}, router)
}
