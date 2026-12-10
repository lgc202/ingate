package v1alpha1

// RateLimitFailureMode 定义限流决策不可用时的降级策略。
type RateLimitFailureMode string

const (
	// RateLimitFailureModeFailOpen 在限流决策不可用时放行请求。
	RateLimitFailureModeFailOpen RateLimitFailureMode = "FailOpen"
	// RateLimitFailureModeFailClosed 在限流决策不可用时拒绝请求。
	RateLimitFailureModeFailClosed RateLimitFailureMode = "FailClosed"
)

// RateLimitMetric 表示限流计量维度。
type RateLimitMetric string

const (
	// RateLimitMetricRequests 按请求次数计量。
	RateLimitMetricRequests RateLimitMetric = "Requests"
	// RateLimitMetricTokens 按 Token 用量计量。
	RateLimitMetricTokens RateLimitMetric = "Tokens"
)

// RateLimitWindow 表示固定计数窗口。
type RateLimitWindow string

const (
	// RateLimitWindowSecond 表示一秒窗口。
	RateLimitWindowSecond RateLimitWindow = "Second"
	// RateLimitWindowMinute 表示一分钟窗口。
	RateLimitWindowMinute RateLimitWindow = "Minute"
	// RateLimitWindowDay 表示 UTC 自然日。
	RateLimitWindowDay RateLimitWindow = "Day"
)

// RouteRateLimitConfig 定义单条路由的限流策略。
type RouteRateLimitConfig struct {
	// FailureMode 省略时默认 FailOpen。
	FailureMode RateLimitFailureMode `json:"failureMode,omitempty"`
	// Rules 按声明顺序保存同时生效的限流规则，至少一条且最多八条。
	// +listType=atomic
	Rules []RateLimitRule `json:"rules"`
}

// RateLimitRule 表示单条限流或配额规则。
type RateLimitRule struct {
	// Name 是同一资源内的稳定规则标识，调整 Limit 时保留窗口已用量。
	Name string `json:"name"`
	// Metric 指定窗口内累计的计量维度。
	Metric RateLimitMetric `json:"metric"`
	// Window 指定固定计数窗口。
	Window RateLimitWindow `json:"window"`
	// Limit 是窗口内允许的最大数量，取值为 1 至 1_000_000_000_000。
	Limit int64 `json:"limit"`
}
