package accesslog

import (
	"regexp"
	"strings"
	"time"
)

// PublicLogName 标识由公网监听器发出的 Envoy ALS 流。
const PublicLogName = "ingate-public"

// RateLimitMetadataNamespace 是 Envoy 在公网限流 Filter 中写入 RLS 决策的命名空间。
const RateLimitMetadataNamespace = "ingate.ratelimit"

// StartTimeHeader 由公网 Envoy 写入，供 AI Proxy 关联原始请求时间。
const StartTimeHeader = "x-ingate-request-start-time"

var requestIDPattern = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

var (
	minQueryTime = time.Date(1900, 1, 1, 0, 0, 0, 0, time.UTC)
	maxQueryTime = time.Date(2299, 12, 31, 23, 59, 59, 999_000_000, time.UTC)
)

// ValidRequestID 检查 Envoy 生成的规范 UUID 表示。
func ValidRequestID(id string) bool {
	return requestIDPattern.MatchString(id)
}

// ValidQueryTime 判断时间是否可在明细列 DateTime64(3) 中表示。
// 上界是最后一个可存储的毫秒，向上取整的查询边界也不会溢出。
func ValidQueryTime(t time.Time) bool {
	return !t.Before(minQueryTime) && !t.After(maxQueryTime)
}

// HostNamespace 从可信入口的编译名称取命名空间。
func HostNamespace(name string) string {
	parts := strings.SplitN(name, "/", 3)
	if len(parts) != 3 || parts[0] != "gateway" {
		return ""
	}

	return parts[1]
}

// RouteNamespace 从 Envoy 路由名称恢复命名空间，未匹配时返回空。
func RouteNamespace(name string) string {
	if rest, ai := strings.CutPrefix(name, "ai/ingress/"); ai {
		rest = strings.TrimPrefix(rest, "model-list/")
		if namespace := HostNamespace(rest); namespace != "" {
			return namespace
		}
	}

	namespace, _, ok := strings.Cut(name, "/")
	if !ok {
		return ""
	}

	return namespace
}

// Truncate 限制日志字段字符数，截短时复制前缀避免保留原正文的内存。
func Truncate(value string, limit int) string {
	if limit <= 0 {
		return ""
	}

	for index := range value {
		if limit == 0 {
			return strings.Clone(value[:index])
		}

		limit--
	}

	return value
}
