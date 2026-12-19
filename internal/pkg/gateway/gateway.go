// Package gateway 定义控制面与数据面共同遵守的极薄网关运行期约定：
// 逻辑集群/实例组默认值、Delta ADS 资源类型标识、Envoy 内部可信头、固定 AI 入口路径、
// 共享枚举以及定点微美元计费公式。本包仅依赖 Go 标准库，零外部依赖。
package gateway

const (
	// DefaultCluster 是单机与默认集群部署使用的逻辑数据面集群标识。
	DefaultCluster = "default"
	// DefaultInstanceGroup 是默认的数据面灰度实例组标识。
	DefaultInstanceGroup = "default"

	microsPerMillion = 1_000_000
)

const (
	// AIResourceType 是 AI 数据面（含上游凭据）订阅的 Delta ADS 类型标识。
	AIResourceType = "type.googleapis.com/aidataplane.v1.Resource"
	// EdgeResourceType 是 Edge 数据面（零上游凭据，仅含策略/调用方/封禁信息）订阅的 Delta ADS 类型标识。
	EdgeResourceType = "type.googleapis.com/aidataplane.v1.EdgeResource"
	// IdentityMetadataNamespace 是 ext_proc 写入 Envoy Dynamic Metadata 的命名空间。
	IdentityMetadataNamespace = "ingate.identity"
)

const (
	// EntryProtocolHeader 标识 Envoy 已选择的模型或 MCP 入口，必须由 Envoy 覆盖客户端值。
	EntryProtocolHeader = "x-ingate-ai-entry-protocol"
	// ListenerPortHeader 标识 Envoy 已匹配的公共 Listener 端口。
	ListenerPortHeader = "x-ingate-ai-listener-port"
	// HostNameHeader 标识 Envoy 已匹配的编译 Host 名称（格式 gateway/<ns>/<gw>/<listener>）。
	HostNameHeader = "x-ingate-ai-host"
	// EntrySchemeHeader 由 Envoy 覆盖，用于 MCP 校验外部 Origin。
	EntrySchemeHeader = "x-ingate-ai-entry-scheme"
	// TargetHeader 只在受保护的 ai → egress.sock 出口传递已选目标，不能由客户端透传。
	TargetHeader = "x-ingate-ai-target"
	// ConsumerHeader 是 ext_proc 鉴权后注入的可信调用方标识头（入口先剥离客户端伪造值）。
	ConsumerHeader = "x-ingate-consumer"
	// ConsumerUIDHeader 是 ext_proc 鉴权后注入的可信调用方实例 UID 头。
	ConsumerUIDHeader = "x-ingate-consumer-uid"
	// PrincipalHeader 是 ext_proc 账号识别后注入的可信业务账号主体头（入口先剥离客户端伪造值）。
	PrincipalHeader = "x-ingate-principal"
	// SessionDegradedHeader 标记会话存储降级放行（入口先剥离客户端伪造值）。
	SessionDegradedHeader = "x-ingate-session-degraded"
	// ExtProcMetaNamespace 是 Envoy 经 ExtProcPerRoute.GrpcInitialMetadata 传递给 ext_proc 的可信命名空间。
	ExtProcMetaNamespace = "x-ingate-meta-namespace"
	// ExtProcMetaRouteName 是 Envoy 经 ExtProcPerRoute.GrpcInitialMetadata 传递给 ext_proc 的可信路由名称。
	ExtProcMetaRouteName = "x-ingate-meta-route"
)

const (
	// ModelChatCompletionsPath 是模型 Chat Completions 固定入口路径。
	ModelChatCompletionsPath = "/v1/chat/completions"
	// ModelResponsesPath 是模型 Responses 固定入口路径。
	ModelResponsesPath = "/v1/responses"
	// ModelMessagesPath 是 Anthropic Messages 固定入口路径。
	ModelMessagesPath = "/v1/messages"
	// ModelListPath 是模型列表固定入口路径。
	ModelListPath = "/v1/models"
)

// AIProvider 表示模型上游服务使用的 API 协议提供方。
type AIProvider string

const (
	AIProviderOpenAI    AIProvider = "openai"
	AIProviderAnthropic AIProvider = "anthropic"
)

// PrincipalSource 标识从流量中提取业务账号主体的来源位置。
type PrincipalSource string

const (
	// PrincipalSourceHeader 从指定请求头直接提取账号标识。
	PrincipalSourceHeader PrincipalSource = "header"
	// PrincipalSourceJWTClaim 从 Authorization Bearer JWT Payload 中提取指定 Claim。
	PrincipalSourceJWTClaim PrincipalSource = "jwt_claim"
	// PrincipalSourceSessionCookie 通过 Cookie 中的不透明 Session Token 查询 session.Store 反查账号。
	PrincipalSourceSessionCookie PrincipalSource = "session_cookie"
	// PrincipalSourceSessionHeader 通过自定义请求头中的不透明 Session Token 查询 session.Store 反查账号。
	PrincipalSourceSessionHeader PrincipalSource = "session_header"
)

// NormalizeCluster 将空集群名归一化为 DefaultCluster。
func NormalizeCluster(cluster string) string {
	if cluster == "" {
		return DefaultCluster
	}

	return cluster
}

// NormalizeInstanceGroup 将空实例组名归一化为 DefaultInstanceGroup。
func NormalizeInstanceGroup(group string) string {
	if group == "" {
		return DefaultInstanceGroup
	}

	return group
}

// EstimateCostMicros 使用向上取整的定点整数算法计算一次推理的微美元费用，避免浮点精度漂移。
func EstimateCostMicros(
	inputPerMillionMicros, cachedInputPerMillionMicros, outputPerMillionMicros int64,
	inputTokens, cachedInputTokens, outputTokens int64,
) int64 {
	var total int64
	if inputTokens > 0 && inputPerMillionMicros > 0 {
		total += (inputTokens*inputPerMillionMicros + microsPerMillion - 1) / microsPerMillion
	}

	if cachedInputTokens > 0 && cachedInputPerMillionMicros > 0 {
		total += (cachedInputTokens*cachedInputPerMillionMicros + microsPerMillion - 1) / microsPerMillion
	}

	if outputTokens > 0 && outputPerMillionMicros > 0 {
		total += (outputTokens*outputPerMillionMicros + microsPerMillion - 1) / microsPerMillion
	}

	return total
}
