// Package aidataplane 定义控制面的 AI 编译中间表示，以及两侧共用的入口和目标约定。
// 领域引用由 Controller 提前解析；Proxy 通过 api/aidataplane/v1 订阅独立 protobuf 资源，
// 不接收这里的完整 Config 或网络端点。服务启动参数属于各组件的 conf。
package aidataplane

// FormatVersionV1 是当前支持的序列化格式，不是软件版本。
const FormatVersionV1 = "v1"

// Config 是发布器使用的完整 AI 中间表示，不是 AI Proxy 的 ADS 消息。
// 空数组表示撤销全部 AI 路由。
// 必填但允许为空的字符串使用 *string：nil 非法，指向空字符串的值合法。
type Config struct {
	FormatVersion   string           `json:"formatVersion"`
	Listeners       []Listener       `json:"listeners"`
	Backends        []Backend        `json:"backends"`
	NetworkBackends []NetworkBackend `json:"networkBackends"`
}

// Listener 汇总一个已接纳端口上的模型与 MCP 主机匹配。
type Listener struct {
	Port  int32  `json:"port"`
	Hosts []Host `json:"hosts"`
}

// Host 是一个 Gateway Listener 的有效主机名及其已排序路由。
type Host struct {
	Name     string  `json:"name"`
	Hostname *string `json:"hostname"`
	// ModelRoutes 与 MCPRoutes 的顺序由 Controller 决定，消费者取首个命中项。
	ModelRoutes []ModelRoute `json:"modelRoutes"`
	MCPRoutes   []MCPRoute   `json:"mcpRoutes"`
}

// ModelRoute 是一条已展开的模型匹配，不再包含领域 parentRefs。
type ModelRoute struct {
	Name    string        `json:"name"`
	Headers []HeaderMatch `json:"headers"`
	// Targets 必须非 nil；空切片表示无可用上游（保留匹配并拒绝，不跳到下一条规则）。
	Targets []ModelRouteTarget `json:"targets"`
}

// ModelRouteTarget 保存单个可用候选后端及其分流权重与故障降级优先级。
type ModelRouteTarget struct {
	BackendName string `json:"backendName"`
	Weight      int32  `json:"weight"`
	Priority    int32  `json:"priority"`
}

// HeaderMatch 匹配 Proxy 从请求中提取的模型，不信任客户端同名 Header。
// 首版只接受 x-ai-eg-model 的 Exact 匹配；空 Headers 表示 catch-all。
type HeaderMatch struct {
	Name  string          `json:"name"`
	Type  HeaderMatchType `json:"type"`
	Value string          `json:"value"`
}

// HeaderMatchType 是模型条件的匹配方式。
type HeaderMatchType string

// HeaderMatchExact 精确匹配提取后的模型名。
const HeaderMatchExact HeaderMatchType = "Exact"

// Backend 是按路由规则生成的协议绑定，不是 AIBackend 领域资源。
type Backend struct {
	Name   string    `json:"name"`
	Schema APISchema `json:"schema"`
	// ModelNameOverride 必须非 nil；指向空字符串时保留请求中的模型名。
	ModelNameOverride  *string `json:"modelNameOverride"`
	NetworkBackendName string  `json:"networkBackendName"`
}

// APISchema 是已默认化的上游协议格式，支持 OpenAI 与 Anthropic。
type APISchema struct {
	Name   APISchemaName `json:"name"`
	Prefix string        `json:"prefix"`
}

// APISchemaName 是协议绑定的上游 API 格式。
type APISchemaName string

const (
	// APISchemaOpenAI 表示 OpenAI 格式，不承诺支持其全部操作。
	APISchemaOpenAI APISchemaName = "OpenAI"
	// APISchemaAnthropic 表示 Anthropic Messages 格式，不承诺支持其全部操作。
	APISchemaAnthropic APISchemaName = "Anthropic"
)

// MCPRoute 关联一个精确入口路径与有序的上游目标。
type MCPRoute struct {
	Name    string           `json:"name"`
	Path    string           `json:"path"`
	Targets []MCPRouteTarget `json:"targets"`
}

// MCPRouteTarget 保存网络后端与固定上游路径，零值表示不可用。
type MCPRouteTarget struct {
	BackendName string `json:"backendName"`
	BackendPath string `json:"backendPath"`
}

// NetworkBackend 保存当前配置引用的网络快照，不让 Go 自建端点池。
type NetworkBackend struct {
	Name      string     `json:"name"`
	Endpoints []Endpoint `json:"endpoints"`
	// TLS 省略或 null 表示明文 HTTP；存在时必须包含固定身份和 System 信任根。
	TLS *BackendTLSSettings `json:"tls,omitempty"`
}

// BackendTLSSettings 保存 Envoy 出口的 TLS 身份，不包含证书或凭据。
type BackendTLSSettings struct {
	SNI                     string `json:"sni"`
	WellKnownCACertificates string `json:"wellKnownCACertificates"`
}

// Endpoint 是 Envoy 出口使用的地址、端口和相对权重。
type Endpoint struct {
	Address string `json:"address"`
	Port    int32  `json:"port"`
	Weight  int32  `json:"weight"`
}
