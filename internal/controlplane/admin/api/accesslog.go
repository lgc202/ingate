package api

import (
	"errors"
	"time"
)

// ModelAccessDetail 描述模型请求的访问日志扩展字段。
type ModelAccessDetail struct {
	RouteName      string  `json:"routeName"`
	Consumer       string  `json:"consumer"`
	BackendName    string  `json:"backendName"`
	RequestedModel string  `json:"requestedModel"`
	UpstreamModel  string  `json:"upstreamModel"`
	InputTokens    *uint64 `json:"inputTokens,omitempty"`
	OutputTokens   *uint64 `json:"outputTokens,omitempty"`
	Interrupted    bool    `json:"interrupted"`
	Reason         string  `json:"reason"`
	Fallback       bool    `json:"fallback"`
	AttemptCount   uint32  `json:"attemptCount"`
}

// MCPAccessDetail 描述 MCP 请求的访问日志扩展字段。
type MCPAccessDetail struct {
	RouteName   string `json:"routeName"`
	Consumer    string `json:"consumer"`
	BackendName string `json:"backendName"`
	MCPMethod   string `json:"mcpMethod"`
	MCPName     string `json:"mcpName"`
	Interrupted bool   `json:"interrupted"`
	Reason      string `json:"reason"`
}

// AccessLog 描述单条已落库的访问日志记录。
type AccessLog struct {
	RequestID       string             `json:"requestId"`
	StartTime       *time.Time         `json:"startTime"`
	DurationMs      uint64             `json:"durationMs"`
	Method          string             `json:"method"`
	Path            string             `json:"path"`
	RouteName       string             `json:"routeName"`
	UpstreamCluster string             `json:"upstreamCluster"`
	StatusCode      uint32             `json:"statusCode"`
	ResponseDetail  string             `json:"responseDetail"`
	RateLimitRule   string             `json:"rateLimitRule"`
	Model           *ModelAccessDetail `json:"model,omitempty"`
	MCP             *MCPAccessDetail   `json:"mcp,omitempty"`
}

// AccessLogStats 描述时间窗口内访问日志与模型用量聚合指标。
type AccessLogStats struct {
	RequestCount      uint64   `json:"requestCount"`
	Response4xxCount  uint64   `json:"response4xxCount"`
	Response5xxCount  uint64   `json:"response5xxCount"`
	AverageDurationMs *float64 `json:"averageDurationMs,omitempty"`
	Response4xxRate   *float64 `json:"response4xxRate,omitempty"`
	Response5xxRate   *float64 `json:"response5xxRate,omitempty"`
	InputTokens       *uint64  `json:"inputTokens,omitempty"`
	OutputTokens      *uint64  `json:"outputTokens,omitempty"`
}

// AccessLogStatsBucket 描述单个时间桶的聚合统计。
type AccessLogStatsBucket struct {
	StartTime *time.Time      `json:"startTime"`
	Stats     *AccessLogStats `json:"stats"`
}

// ModelUsageGroup 描述按维度聚合的模型用量条目。
type ModelUsageGroup struct {
	Key          string  `json:"key"`
	InputTokens  *uint64 `json:"inputTokens,omitempty"`
	OutputTokens *uint64 `json:"outputTokens,omitempty"`
}

// MCPUsageStats 描述时间窗口内 MCP 用量聚合指标。
type MCPUsageStats struct {
	RequestCount     uint64   `json:"requestCount"`
	ErrorCount       uint64   `json:"errorCount"`
	InterruptedCount uint64   `json:"interruptedCount"`
	ErrorRate        *float64 `json:"errorRate,omitempty"`
}

// MCPUsageStatsBucket 描述单个时间桶的 MCP 用量统计。
type MCPUsageStatsBucket struct {
	StartTime *time.Time     `json:"startTime"`
	Stats     *MCPUsageStats `json:"stats"`
}

// MCPUsageGroup 描述按维度聚合的 MCP 用量条目。
type MCPUsageGroup struct {
	Key              string `json:"key"`
	RequestCount     uint64 `json:"requestCount"`
	ErrorCount       uint64 `json:"errorCount"`
	InterruptedCount uint64 `json:"interruptedCount"`
}

// ListAccessLogsRequest 定义 ClickHouse 访问日志游标分页查询参数。
type ListAccessLogsRequest struct {
	StartTime      time.Time `form:"startTime" time_format:"2006-01-02T15:04:05.999999999Z07:00"`
	EndTime        time.Time `form:"endTime" time_format:"2006-01-02T15:04:05.999999999Z07:00"`
	RequestID      string    `form:"requestId"`
	Consumer       string    `form:"consumer"`
	StatusCode     int32     `form:"statusCode" binding:"min=0,max=599"`
	RequestedModel string    `form:"requestedModel"`
	UpstreamModel  string    `form:"upstreamModel"`
	ModelOnly      bool      `form:"modelOnly"`
	MCPOnly        bool      `form:"mcpOnly"`
	MCPMethod      string    `form:"mcpMethod"`
	MCPName        string    `form:"mcpName"`
	PageSize       int       `form:"pageSize" binding:"min=0,max=200"`
	Cursor         string    `form:"cursor"`
}

// ListAccessLogsResponse 定义 ClickHouse 访问日志游标分页响应体。
type ListAccessLogsResponse struct {
	Items      []AccessLog `json:"items"`
	NextCursor string      `json:"nextCursor"`
}

// AccessLogStatsRequest 定义访问日志与 MCP 统计趋势查询参数。
type AccessLogStatsRequest struct {
	StartTime   time.Time `form:"startTime" binding:"required" time_format:"2006-01-02T15:04:05.999999999Z07:00"`
	EndTime     time.Time `form:"endTime" binding:"required" time_format:"2006-01-02T15:04:05.999999999Z07:00"`
	Granularity string    `form:"granularity" binding:"omitempty,oneof=minute hour day"`
	TimeZone    string    `form:"timeZone"`
}

// AccessLogStatsResponse 定义访问日志统计趋势响应体。
type AccessLogStatsResponse struct {
	Totals  *AccessLogStats        `json:"totals"`
	Buckets []AccessLogStatsBucket `json:"buckets"`
}

// ModelUsageRequest 定义模型 Token 用量分组查询参数。
type ModelUsageRequest struct {
	StartTime time.Time `form:"startTime" binding:"required" time_format:"2006-01-02T15:04:05.999999999Z07:00"`
	EndTime   time.Time `form:"endTime" binding:"required" time_format:"2006-01-02T15:04:05.999999999Z07:00"`
	GroupBy   string    `form:"groupBy" binding:"required,oneof=requested_model upstream_model consumer_name"`
}

// ModelUsageResponse 定义模型 Token 用量分组响应体。
type ModelUsageResponse struct {
	Groups []ModelUsageGroup `json:"groups"`
}

// MCPUsageStatsRequest 定义 MCP 调用统计趋势查询参数。
type MCPUsageStatsRequest = AccessLogStatsRequest

// MCPUsageStatsResponse 定义 MCP 调用统计趋势响应体。
type MCPUsageStatsResponse struct {
	Totals  *MCPUsageStats        `json:"totals"`
	Buckets []MCPUsageStatsBucket `json:"buckets"`
}

// MCPUsageRequest 定义 MCP 调用分组查询参数。
type MCPUsageRequest struct {
	StartTime time.Time `form:"startTime" binding:"required" time_format:"2006-01-02T15:04:05.999999999Z07:00"`
	EndTime   time.Time `form:"endTime" binding:"required" time_format:"2006-01-02T15:04:05.999999999Z07:00"`
	GroupBy   string    `form:"groupBy" binding:"required,oneof=mcp_method mcp_name consumer_name"`
}

// MCPUsageResponse 定义 MCP 调用分组响应体。
type MCPUsageResponse struct {
	Groups []MCPUsageGroup `json:"groups"`
}

// Validate 校验 modelOnly 与 mcpOnly 筛选开关互斥。
func (r *ListAccessLogsRequest) Validate() error {
	if r.ModelOnly && r.MCPOnly {
		return errors.New("modelOnly and mcpOnly are mutually exclusive")
	}

	return nil
}
