package extproc

import (
	"context"
	"net"
	"strings"
	"sync"

	typev3 "github.com/envoyproxy/go-control-plane/envoy/type/v3"
)

// RequestContext 封装提供给内置签名 ext_proc 插件的只读请求头与路由上下文。
type RequestContext struct {
	Namespace string
	Host      string
	Method    string
	Path      string
	ClientIP  string
	Headers   map[string]string
}

// PluginAction 描述内置签名插件在请求头阶段的执行结果。
type PluginAction struct {
	RejectStatus typev3.StatusCode
	RejectBody   string
	SetHeaders   map[string]string
	RemoveHeader []string
}

// Plugin 定义运行在 edge 进程内的官方签名内置插件契约。
// 第三方不可信插件一律编译为 Wasm 在 Envoy 沙箱运行，严禁以进程内插件加载。
type Plugin interface {
	Name() string
	OnRequestHeaders(ctx context.Context, req RequestContext) PluginAction
}

// Registry 管理官方签名内置 ext_proc 插件的有界有序执行链。
type Registry struct {
	mu      sync.RWMutex
	order   []string
	plugins map[string]Plugin
}

// NewRegistry 创建预装官方内置安全插件的注册表。
func NewRegistry(builtins ...Plugin) *Registry {
	r := &Registry{
		plugins: make(map[string]Plugin, len(builtins)),
	}

	for _, p := range builtins {
		r.Register(p)
	}

	return r
}

// Register 注册或替换一个命名内置插件。
func (r *Registry) Register(p Plugin) {
	if p == nil || strings.TrimSpace(p.Name()) == "" {
		return
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	if _, exists := r.plugins[p.Name()]; !exists {
		r.order = append(r.order, p.Name())
	}

	r.plugins[p.Name()] = p
}

// RunRequestHeaders 按注册顺序执行所有内置插件，遇到阻断动作立即短路返回。
func (r *Registry) RunRequestHeaders(ctx context.Context, req RequestContext) PluginAction {
	if r == nil {
		return PluginAction{}
	}

	r.mu.RLock()
	list := make([]Plugin, 0, len(r.order))
	for _, name := range r.order {
		if p, ok := r.plugins[name]; ok {
			list = append(list, p)
		}
	}

	r.mu.RUnlock()

	var merged PluginAction
	for _, p := range list {
		act := p.OnRequestHeaders(ctx, req)
		if act.RejectStatus != 0 {
			return act
		}

		if len(act.SetHeaders) > 0 {
			if merged.SetHeaders == nil {
				merged.SetHeaders = make(map[string]string, len(act.SetHeaders))
			}

			for k, v := range act.SetHeaders {
				merged.SetHeaders[k] = v
			}
		}

		merged.RemoveHeader = append(merged.RemoveHeader, act.RemoveHeader...)
	}

	return merged
}

// IPBlocklistPlugin 是内置的源 IP / CIDR 封禁安全插件。
type IPBlocklistPlugin struct {
	blockedIPs   map[string]struct{}
	blockedCIDRs []*net.IPNet
}

// NewIPBlocklistPlugin 根据精确 IP 与 CIDR 列表构造内置封禁插件。
func NewIPBlocklistPlugin(entries []string) *IPBlocklistPlugin {
	p := &IPBlocklistPlugin{
		blockedIPs: make(map[string]struct{}),
	}

	for _, raw := range entries {
		entry := strings.TrimSpace(raw)
		if entry == "" {
			continue
		}

		if _, cidr, err := net.ParseCIDR(entry); err == nil {
			p.blockedCIDRs = append(p.blockedCIDRs, cidr)
			continue
		}

		if ip := net.ParseIP(entry); ip != nil {
			p.blockedIPs[ip.String()] = struct{}{}
		}
	}

	return p
}

// Name 返回插件唯一名称。
func (p *IPBlocklistPlugin) Name() string {
	return "builtin/ip-blocklist"
}

// OnRequestHeaders 命中黑名单 IP 或网段时直接返回 403 Forbidden。
func (p *IPBlocklistPlugin) OnRequestHeaders(_ context.Context, req RequestContext) PluginAction {
	ip := net.ParseIP(strings.TrimSpace(req.ClientIP))
	if ip == nil {
		return PluginAction{}
	}

	if _, blocked := p.blockedIPs[ip.String()]; blocked {
		return PluginAction{
			RejectStatus: typev3.StatusCode_Forbidden,
			RejectBody:   "client ip blocked",
		}
	}

	for _, cidr := range p.blockedCIDRs {
		if cidr.Contains(ip) {
			return PluginAction{
				RejectStatus: typev3.StatusCode_Forbidden,
				RejectBody:   "client ip blocked",
			}
		}
	}

	return PluginAction{}
}
