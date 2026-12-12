package aiproxy

import (
	"context"
	"net"
	"net/http"
	"net/url"
	"time"

	kratoshttp "github.com/go-kratos/kratos/v3/transport/http"

	"github.com/lgc202/ingate/internal/aiproxy/model"
	"github.com/lgc202/ingate/internal/pkg/aidataplane"
)

// newHTTPServer 在受保护的 Unix 入口上装配模型与 MCP 协议分发器。
func newHTTPServer(listener net.Listener, modelProxy, mcpProxy http.Handler) *kratoshttp.Server {
	return kratoshttp.NewServer(
		kratoshttp.Network("unix"),
		kratoshttp.Listener(listener),
		// 显式提供真实 UDS endpoint，避免框架把 Unix 地址当作 TCP 主机解析。
		kratoshttp.Endpoint(&url.URL{Scheme: "unix", Path: listener.Addr().String()}),
		// 关闭尾斜杠重定向：MCP 入口路径由配置决定，代理不得改写客户端请求路径。
		kratoshttp.StrictSlash(false),
		// 普通 Web 的默认请求期限不适用于 SSE；不设置整次请求期限。
		kratoshttp.Timeout(0),
		kratoshttp.Filter(func(http.Handler) http.Handler {
			return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				values := r.Header.Values(aidataplane.EntryProtocolHeader)
				if len(values) == 1 {
					switch values[0] {
					case "model":
						modelProxy.ServeHTTP(w, r)
						return
					case "mcp":
						mcpProxy.ServeHTTP(w, r)
						return
					}
				}

				model.WriteError(w, http.StatusBadRequest, "INVALID_ENTRY_PROTOCOL", "invalid AI proxy entry protocol")
			})
		}),
	)
}

// newEnvoyClient 为已确定的 Envoy 出口 Unix 套接字创建专用连接池，不拨号，也不创建或删除套接字。
// 不读取环境代理、不解压响应、不跟随重定向，不设置截断 SSE 的整体请求期限。
func newEnvoyClient(socket string) *http.Client {
	dialer := &net.Dialer{Timeout: 5 * time.Second}
	transport := &http.Transport{
		// URL 只表达本地 HTTP 请求；无论其中地址为何，都只能连接这个 UDS。
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return dialer.DialContext(ctx, "unix", socket)
		},
		DisableCompression:  true,
		MaxIdleConns:        128,
		MaxIdleConnsPerHost: 128,
		IdleConnTimeout:     90 * time.Second,
	}

	return &http.Client{
		Transport: transport,
		// 直接交付原始 3xx 和正文，不能再次请求 Location 指向的目标。
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}
