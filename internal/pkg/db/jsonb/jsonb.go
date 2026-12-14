package jsonb

// GatewayListener 保存 Gateway JSONB 中的单个监听入口。
type GatewayListener struct {
	Name            string `json:"name"`
	Protocol        string `json:"protocol"`
	Port            uint16 `json:"port"`
	Hostname        string `json:"hostname,omitempty"`
	CertificateName string `json:"certificateName,omitempty"`
}

// BackendEndpoint 保存 Backend JSONB 中的单个后端端点。
type BackendEndpoint struct {
	Address string `json:"address"`
	Port    uint16 `json:"port"`
	Weight  int32  `json:"weight"`
}

// BackendTLSSettings 保存查询投影的 TLS 配置；空指针表示明文 HTTP。
type BackendTLSSettings struct {
	SNI                     string `json:"sni"`
	WellKnownCACertificates string `json:"wellKnownCACertificates"`
}

// UpstreamSecurityPolicy 保存上游认证类型及引用元数据。
type UpstreamSecurityPolicy struct {
	Type   string              `json:"type"`
	APIKey *UpstreamAPIKeyAuth `json:"apiKey,omitempty"`
}

// UpstreamAPIKeyAuth 保存同空间 Secret 引用及请求头格式。
type UpstreamAPIKeyAuth struct {
	SecretName string  `json:"secretName"`
	Header     string  `json:"header,omitempty"`
	Prefix     *string `json:"prefix,omitempty"`
}

// RouteParent 保存路由 JSONB 中的 Gateway 引用。
type RouteParent struct {
	Name        string `json:"name"`
	SectionName string `json:"sectionName,omitempty"`
}

// HTTPRouteRule 保存有序规则配置，Name 不决定匹配优先级。
type HTTPRouteRule struct {
	Name        string                `json:"name,omitempty"`
	Matches     []HTTPRouteMatch      `json:"matches"`
	BackendRefs []HTTPRouteBackendRef `json:"backendRefs"`
}

// HTTPRouteMatch 保存 API Server 已展开缺省值的路径条件。
type HTTPRouteMatch struct {
	PathType  string `json:"pathType"`
	PathValue string `json:"pathValue"`
}

// HTTPRouteBackendRef 保存规则引用的稳定 Backend 名称。
type HTTPRouteBackendRef struct {
	Name string `json:"name"`
}

// RateLimit 保存路由请求限流配置及规则的声明顺序。
type RateLimit struct {
	FailureMode string          `json:"failureMode"`
	Rules       []RateLimitRule `json:"rules"`
}

// RateLimitRule 保存固定窗口内的请求上限。
type RateLimitRule struct {
	Name   string `json:"name"`
	Metric string `json:"metric"`
	Window string `json:"window"`
	Limit  int64  `json:"limit"`
}

// ModelRouteAuthentication 保存路由鉴权与授权配置。
type ModelRouteAuthentication struct {
	Mode   string            `json:"mode"`
	Grants []ModelRouteGrant `json:"grants,omitempty"`
}

// ModelRouteGrant 保存调用方在本路由可访问的模型。
type ModelRouteGrant struct {
	ConsumerName string   `json:"consumerName"`
	Models       []string `json:"models,omitempty"`
}

// ModelRouteRule 保存有序规则配置，Name 不决定匹配优先级。
type ModelRouteRule struct {
	Name        string                 `json:"name,omitempty"`
	Matches     []ModelRouteMatch      `json:"matches"`
	BackendRefs []ModelRouteBackendRef `json:"backendRefs"`
}

// ModelRouteMatch 保存 AND 关系的模型 Header 条件；空条件表示所有模型。
type ModelRouteMatch struct {
	Headers []ModelRouteHeaderMatch `json:"headers,omitempty"`
}

// ModelRouteHeaderMatch 保存模型名称的匹配条件，不改写名称大小写或值。
type ModelRouteHeaderMatch struct {
	Name  string `json:"name"`
	Type  string `json:"type,omitempty"`
	Value string `json:"value"`
}

// ModelRouteBackendRef 保存 AIBackend 引用及可选的出站模型名覆盖、分流权重与故障降级优先级。
type ModelRouteBackendRef struct {
	Name              string `json:"name"`
	ModelNameOverride string `json:"modelNameOverride,omitempty"`
	Weight            *int32 `json:"weight,omitempty"`
	Priority          int32  `json:"priority,omitempty"`
}

// MCPRouteBackendRef 保存后端名称、工具前缀和上游工具白名单。
type MCPRouteBackendRef struct {
	Name string `json:"name"`
	// ToolPrefix 是该引用在路由内唯一的对外工具名前缀。
	ToolPrefix string   `json:"toolPrefix"`
	Tools      []string `json:"tools,omitempty"`
}

// MCPRouteAuthentication 保存路由鉴权模式及调用方授权。
type MCPRouteAuthentication struct {
	Mode   string          `json:"mode"`
	Grants []MCPRouteGrant `json:"grants,omitempty"`
}

// MCPRouteGrant 保存调用方的稳定名称及授权工具范围。
type MCPRouteGrant struct {
	ConsumerName string   `json:"consumerName"`
	Tools        []string `json:"tools,omitempty"`
}
