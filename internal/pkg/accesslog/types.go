package accesslog

import "time"

// Entry 保存公网监听器观察到的请求结果。
type Entry struct {
	RequestID       string
	StartTime       time.Time
	DurationMS      uint64
	Method          string
	Path            string
	RouteName       string
	UpstreamCluster string
	StatusCode      uint32
	ResponseDetail  string
	RateLimitRule   string
}

// Model 保存 AI Proxy 观察到的模型调用结果。nil Token 数表示未知。
type Model struct {
	RouteName      string
	ConsumerName   string
	BackendName    string
	RequestedModel string
	UpstreamModel  string
	InputTokens    *uint64
	OutputTokens   *uint64
	Interrupted    bool
	Reason         string
	Fallback       bool
	AttemptCount   uint32
}

// MCP 保存 AI Proxy 观察到的 MCP 调用结果。
type MCP struct {
	RouteName    string
	ConsumerName string
	BackendName  string
	MCPMethod    string
	MCPName      string
	Interrupted  bool
	Reason       string
}

// Record 保存入口结果和可能迟到的模型或 MCP 详情。
type Record struct {
	Entry Entry
	Model *Model
	MCP   *MCP
}

// Query 限制命名空间和请求列表的检索范围。
type Query struct {
	Namespace       string
	RequestID       string
	ConsumerName    string
	RequestedModel  string
	UpstreamModel   string
	ModelOnly       bool
	MCPOnly         bool
	MCPMethod       string
	MCPName         string
	StatusCode      int32
	StartTime       time.Time
	EndTime         time.Time
	BeforeTime      time.Time
	BeforeRequestID string
	Limit           int
}

// StatsQuery 限制访问日志统计的范围和时间桶。
type StatsQuery struct {
	Namespace   string
	StartTime   time.Time
	EndTime     time.Time
	Granularity string
	TimeZone    string
}

// Stats 保存可跨时间桶累加的计数。Token 样本数用于区分未知和零。
type Stats struct {
	Requests      uint64
	Responses4xx  uint64
	Responses5xx  uint64
	DurationMS    uint64
	InputTokens   uint64
	InputSamples  uint64
	OutputTokens  uint64
	OutputSamples uint64
}

// StatsBucket 保存一个时间桶与其中的计数。
type StatsBucket struct {
	StartTime time.Time
	Stats     Stats
}

// ModelUsageQuery 限制模型用量分组的命名空间、时间范围和维度。
type ModelUsageQuery struct {
	Namespace string
	StartTime time.Time
	EndTime   time.Time
	GroupBy   string
}

// ModelUsageGroup 保存一组已上报的 Token 用量。nil 表示该项没有上报。
type ModelUsageGroup struct {
	Key          string
	InputTokens  *uint64
	OutputTokens *uint64
}

// MCPUsageStats 保存 MCP 调用的可累加计数。
type MCPUsageStats struct {
	Requests    uint64
	Errors      uint64
	Interrupted uint64
}

// MCPUsageBucket 保存一个时间桶内的 MCP 调用计数。
type MCPUsageBucket struct {
	StartTime time.Time
	Stats     MCPUsageStats
}

// MCPUsageQuery 限制 MCP 用量分组的命名空间、时间范围和维度。
type MCPUsageQuery struct {
	Namespace string
	StartTime time.Time
	EndTime   time.Time
	GroupBy   string
}

// MCPUsageGroup 保存一个维度值对应的 MCP 调用汇总。
type MCPUsageGroup struct {
	Key         string
	Requests    uint64
	Errors      uint64
	Interrupted uint64
}
