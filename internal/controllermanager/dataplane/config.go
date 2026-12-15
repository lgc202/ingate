// Package dataplane 定义 Controller 交给数据面适配器的已接纳配置。
package dataplane

import (
	aidataplanev1 "github.com/lgc202/ingate/internal/pkg/rpc/gen/aidataplane/v1"
	"github.com/lgc202/ingate/pkg/apis/gateway"
)

// AIResource 是一个由作用域和名称定位的只读 AI ADS 编译输入。
type AIResource interface {
	Equal(AIResource) bool
	Compile(string) (*aidataplanev1.Resource, error)
}

// Config 是一次完整发布的期望配置；空集合表示移除已发布的资源。
// 发布器只读使用输入，在缓存中保留资源时拥有自己的副本。
type Config struct {
	Listeners []Listener
	Backends  []Backend
}

// Listener 是共享数据面上独占一个端口的 HTTP 入口。
type Listener struct {
	Port  int32
	Hosts []Host
}

// Host 是一个 Gateway Listener 占用的主机名及其路由。
type Host struct {
	// Name 是包含来源资源作用域的编译标识，不是用户展示名称。
	Name     string
	Hostname string
	TLS      *ListenerTLSSettings

	// Routes 已按创建时间、Namespace、资源名称和规则列表顺序排列；适配器稳定排序路径优先级。
	Routes []Route
}

// ListenerTLSSettings 保存 Envoy SDS 所需的服务端证书和稳定引用。
type ListenerTLSSettings struct {
	Name        string
	Certificate string
	PrivateKey  string
}

// Route 将一个 Host 上的路径匹配关联到后端。
// PathPrefix 的 Path 已去除尾斜杠，根路径除外。
type Route struct {
	// Name 是包含来源 HTTPRoute 作用域、规则和匹配序号的编译标识。
	Name     string
	PathType PathMatchType
	Path     string
	// BackendName 是包含作用域的编译标识；为空时保持匹配并返回 HTTP 500，不转发到其他规则。
	BackendName string
	RateLimit   *RouteRateLimit
}

// RouteRateLimit 保存多个路径匹配共享的 HTTPRoute 限流规则与预算主体。
type RouteRateLimit struct {
	Namespace string
	Name      string
	gateway.RateLimitConfig
}

// PathMatchType 是数据面使用的路径匹配方式。
type PathMatchType string

const (
	// PathMatchExact 匹配完整路径。
	PathMatchExact PathMatchType = "Exact"
	// PathMatchPrefix 按路径段匹配前缀。
	PathMatchPrefix PathMatchType = "PathPrefix"
)

// Backend 是一组可供 Route 引用的后端地址。
type Backend struct {
	// Name 是来源 Backend 的作用域标识，必须与 Route.BackendName 一致。
	Name string
	// Endpoints 已按地址、端口和权重排列。
	Endpoints []Endpoint
	TLS       *BackendTLSSettings
}

// BackendTLSSettings 是全部端点共享的已校验 DNS 身份，信任根固定为 System。
type BackendTLSSettings struct {
	SNI string
}

// Endpoint 是一个后端地址及其相对权重。
type Endpoint struct {
	Address string
	Port    int32
	Weight  int32
}
