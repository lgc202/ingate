package als

import (
	"errors"
	"strings"
	"time"

	envoylogv3 "github.com/envoyproxy/go-control-plane/envoy/data/accesslog/v3"
	"github.com/twmb/franz-go/pkg/kgo"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lgc202/ingate/internal/pkg/accesslog"
	alsv1 "github.com/lgc202/ingate/internal/pkg/rpc/gen/als/v1"
)

func buildHTTPEvent(log *envoylogv3.HTTPAccessLogEntry) (*alsv1.AccessEvent, bool) {
	common := log.GetCommonProperties()
	namespace := accesslog.RouteNamespace(common.GetRouteName())
	if namespace == "" {
		return nil, false
	}

	request := log.GetRequest()
	path, _, _ := strings.Cut(request.GetPath(), "?")
	response := log.GetResponse()
	detail := response.GetResponseCodeDetails()

	return &alsv1.AccessEvent{
		Namespace: namespace,
		RequestId: request.GetRequestId(),
		StartTime: normalizedTime(common.GetStartTime()),
		Payload: &alsv1.AccessEvent_AccessLog{AccessLog: &alsv1.HTTPAccessLog{
			Method:          accesslog.Truncate(request.GetRequestMethod().String(), 16),
			Path:            accesslog.Truncate(path, 1024),
			RouteName:       accesslog.Truncate(common.GetRouteName(), 768),
			UpstreamCluster: accesslog.Truncate(common.GetUpstreamCluster(), 768),
			StatusCode:      response.GetResponseCode().GetValue(),
			ResponseDetail:  accesslog.Truncate(detail, 255),
			RateLimitRule:   httpRateLimitRule(log, detail),
			DurationMs:      uint64(max(common.GetDuration().AsDuration().Milliseconds(), 0)),
		}},
	}, true
}

func buildModelEvent(log *alsv1.ModelLog) (*alsv1.AccessEvent, bool) {
	if log == nil {
		return nil, false
	}

	return &alsv1.AccessEvent{
		Namespace: log.GetNamespace(),
		RequestId: log.GetRequestId(),
		StartTime: normalizedTime(log.GetStartTime()),
		Payload: &alsv1.AccessEvent_ModelLog{ModelLog: &alsv1.ModelAccessLog{
			RouteName:      accesslog.Truncate(log.GetRouteName(), 768),
			ConsumerName:   accesslog.Truncate(log.GetConsumerName(), 253),
			BackendName:    accesslog.Truncate(log.GetBackendName(), 768),
			RequestedModel: accesslog.Truncate(log.GetRequestedModel(), accesslog.MaxModelNameRunes),
			UpstreamModel:  accesslog.Truncate(log.GetUpstreamModel(), accesslog.MaxModelNameRunes),
			InputTokens:    log.InputTokens,
			OutputTokens:   log.OutputTokens,
			Interrupted:    log.GetInterrupted(),
			Reason:         accesslog.Truncate(log.GetReason(), 64),
			Fallback:       log.GetFallback(),
			AttemptCount:   log.GetAttemptCount(),
		}},
	}, true
}

func buildMCPEvent(log *alsv1.MCPLog) (*alsv1.AccessEvent, bool) {
	if log == nil {
		return nil, false
	}

	return &alsv1.AccessEvent{
		Namespace: log.GetNamespace(),
		RequestId: log.GetRequestId(),
		StartTime: normalizedTime(log.GetStartTime()),
		Payload: &alsv1.AccessEvent_McpLog{McpLog: &alsv1.MCPAccessLog{
			RouteName:    accesslog.Truncate(log.GetRouteName(), 768),
			ConsumerName: accesslog.Truncate(log.GetConsumerName(), 253),
			BackendName:  accesslog.Truncate(log.GetBackendName(), 768),
			McpMethod:    accesslog.Truncate(log.GetMcpMethod(), accesslog.MaxMCPMethodRunes),
			McpName:      accesslog.Truncate(log.GetMcpName(), accesslog.MaxMCPNameRunes),
			Interrupted:  log.GetInterrupted(),
			Reason:       accesslog.Truncate(log.GetReason(), 64),
			StatusCode:   log.GetStatusCode(),
		}},
	}, true
}

func httpRateLimitRule(log *envoylogv3.HTTPAccessLogEntry, detail string) string {
	// 本地响应原因区分网关限流、限流服务故障和上游响应。
	if detail != "request_rate_limited" {
		return ""
	}

	metadata := log.GetCommonProperties().GetMetadata().GetFilterMetadata()[accesslog.RateLimitMetadataNamespace]

	return accesslog.Truncate(metadata.GetFields()["rule"].GetStringValue(), accesslog.MaxRateLimitRuleRunes)
}

func normalizedTime(timestamp *timestamppb.Timestamp) *timestamppb.Timestamp {
	if !timestamp.IsValid() {
		return nil
	}

	return timestamppb.New(timestamp.AsTime().Truncate(time.Millisecond))
}

func kafkaRecord(event *alsv1.AccessEvent) (*kgo.Record, error) {
	if err := accesslog.ValidateEvent(event); err != nil {
		return nil, err
	}

	value, err := proto.Marshal(event)
	if err != nil {
		return nil, err
	}

	if len(value) > accesslog.MaxEventBytes {
		return nil, errors.New("encoded event exceeds limit")
	}

	return &kgo.Record{
		Topic: accesslog.Topic,
		Key:   []byte(accesslog.PartitionKey(event.GetNamespace(), event.GetRequestId())),
		Value: value,
	}, nil
}
