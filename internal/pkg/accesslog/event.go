// Package accesslog 定义日志生产、消费和查询共用的事件契约。
package accesslog

import (
	"errors"
	"time"

	alsv1 "github.com/lgc202/ingate/internal/pkg/rpc/gen/als/v1"
)

const (
	// Topic 接收公网访问事件、模型事件与 MCP 事件。
	Topic = "ingate.access-logs.v1"
	// TopicPartitions 是访问日志主 Topic 的默认分区数。
	TopicPartitions = 4
	// TopicRetentionMS 是访问日志主 Topic 的默认消息留存时长（1 小时）。
	TopicRetentionMS = "3600000"
	// DeadLetterTopic 保存无法消费的事件坐标。
	DeadLetterTopic = "ingate.access-logs.dlq.v1"
	// DeadLetterTopicPartitions 是死信 Topic 的默认分区数。
	DeadLetterTopicPartitions = 1
	// MaxEventBytes 限制单条编码后的事件大小。
	MaxEventBytes = 16 * 1024
	// MaxBatchSize 限制接收、生产和消费每批的事件数量。
	MaxBatchSize = 128
	// MaxModelNameRunes 限制模型字段在上报队列和明细中的长度。
	MaxModelNameRunes = 255
	// MaxMCPMethodRunes 限制 MCP 方法名在上报队列和明细中的长度。
	MaxMCPMethodRunes = 128
	// MaxMCPNameRunes 限制 MCP 工具、资源或提示名在上报队列和明细中的长度。
	MaxMCPNameRunes = 255
	// MaxRateLimitRuleRunes 限制限流规则名在上报队列和明细中的长度。
	MaxRateLimitRuleRunes = 128
	// DetailRetentionDays 包含当前 UTC 日和此前七个完整 UTC 日。
	DetailRetentionDays = 8
)

// PartitionKey 让同一请求的各类事件和它们的副本进入同一分区。
func PartitionKey(namespace, requestID string) string {
	return namespace + "/" + requestID
}

// EventType 返回存储使用的事件类型。空字符串表示缺少受支持的载荷。
func EventType(event *alsv1.AccessEvent) string {
	switch {
	case event.GetAccessLog() != nil:
		return "access_log"
	case event.GetModelLog() != nil:
		return "model_log"
	case event.GetMcpLog() != nil:
		return "mcp_log"
	default:
		return ""
	}
}

// ValidateEvent 检查各类日志共享的身份和时间契约。
func ValidateEvent(event *alsv1.AccessEvent) error {
	if !ValidRequestID(event.GetRequestId()) || !isDNS1123Label(event.GetNamespace()) {
		return errors.New("invalid event identity")
	}

	start := event.GetStartTime()
	if !start.IsValid() || !ValidQueryTime(start.AsTime()) || start.GetNanos()%int32(time.Millisecond) != 0 {
		return errors.New("invalid event start time")
	}

	if EventType(event) == "" {
		return errors.New("missing event payload")
	}

	code := event.GetAccessLog().GetStatusCode()
	if code == 0 {
		code = event.GetMcpLog().GetStatusCode()
	}

	if code != 0 && (code < 100 || code > 599) {
		return errors.New("invalid response status")
	}

	return nil
}

func isDNS1123Label(value string) bool {
	if len(value) == 0 || len(value) > 63 {
		return false
	}

	for i := 0; i < len(value); i++ {
		c := value[i]
		alphanumeric := c >= 'a' && c <= 'z' || c >= '0' && c <= '9'
		if !alphanumeric && c != '-' || (i == 0 || i == len(value)-1) && !alphanumeric {
			return false
		}
	}

	return true
}
