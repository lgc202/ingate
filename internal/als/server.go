package als

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"runtime/debug"
	"strings"
	"time"

	envoylogv3 "github.com/envoyproxy/go-control-plane/envoy/data/accesslog/v3"
	envoyalsv3 "github.com/envoyproxy/go-control-plane/envoy/service/accesslog/v3"
	"github.com/grpc-ecosystem/go-grpc-middleware/v2/interceptors/recovery"
	"github.com/twmb/franz-go/pkg/kgo"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	alsv1 "github.com/lgc202/ingate/api/als/v1"
	"github.com/lgc202/ingate/internal/pkg/accesslog"
)

type receiver struct {
	envoyalsv3.UnimplementedAccessLogServiceServer
	alsv1.UnimplementedModelLogServiceServer
	alsv1.UnimplementedMCPLogServiceServer

	enqueue func([]*kgo.Record) bool
	logger  *slog.Logger
}

func newServer(enqueue func([]*kgo.Record) bool, logger *slog.Logger) *grpc.Server {
	recoverPanic := recovery.WithRecoveryHandlerContext(func(ctx context.Context, value any) error {
		logger.ErrorContext(ctx, "ALS handler panicked", "panic", value, "stack", string(debug.Stack()))

		return status.Error(codes.Internal, "access log service internal error")
	})

	server := grpc.NewServer(
		grpc.UnaryInterceptor(recovery.UnaryServerInterceptor(recoverPanic)),
		grpc.StreamInterceptor(recovery.StreamServerInterceptor(recoverPanic)),
	)
	receiver := &receiver{enqueue: enqueue, logger: logger}
	envoyalsv3.RegisterAccessLogServiceServer(server, receiver)
	alsv1.RegisterModelLogServiceServer(server, receiver)
	alsv1.RegisterMCPLogServiceServer(server, receiver)

	return server
}

// StreamAccessLogs 接收公网 Envoy 上报。协议没有逐批持久化应答。
func (r *receiver) StreamAccessLogs(stream envoyalsv3.AccessLogService_StreamAccessLogsServer) error {
	first, err := stream.Recv()
	if errors.Is(err, io.EOF) {
		return nil
	}

	if err != nil {
		return err
	}

	if first.GetIdentifier().GetLogName() != accesslog.PublicLogName {
		return status.Error(codes.InvalidArgument, "invalid Envoy access log stream")
	}

	for batch := first; ; {
		r.receiveHTTP(batch)
		batch, err = stream.Recv()
		if errors.Is(err, io.EOF) {
			return nil
		}

		if err != nil {
			return err
		}
	}
}

// ReportModelLogs 原子接收整批，队列积压时允许上报方重试。
func (r *receiver) ReportModelLogs(_ context.Context, request *alsv1.ReportModelLogsRequest) (*alsv1.ReportModelLogsResponse, error) {
	logs := request.GetLogs()
	if len(logs) == 0 || len(logs) > accesslog.MaxBatchSize {
		return nil, status.Error(codes.InvalidArgument, "invalid model access log batch size")
	}

	records := make([]*kgo.Record, 0, len(logs))
	for _, log := range logs {
		if log == nil {
			return nil, status.Error(codes.InvalidArgument, "invalid model access log event")
		}

		event := &alsv1.AccessEvent{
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
			}},
		}
		record, err := kafkaRecord(event)
		if err != nil {
			return nil, status.Error(codes.InvalidArgument, "invalid model access log event")
		}

		records = append(records, record)
	}

	if !r.enqueue(records) {
		return nil, status.Error(codes.Unavailable, "access log queue is full")
	}

	return &alsv1.ReportModelLogsResponse{}, nil
}

// ReportMCPLogs 原子接收整批 MCP 日志，队列积压时允许上报方重试。
func (r *receiver) ReportMCPLogs(_ context.Context, request *alsv1.ReportMCPLogsRequest) (*alsv1.ReportMCPLogsResponse, error) {
	logs := request.GetLogs()
	if len(logs) == 0 || len(logs) > accesslog.MaxBatchSize {
		return nil, status.Error(codes.InvalidArgument, "invalid MCP access log batch size")
	}

	records := make([]*kgo.Record, 0, len(logs))
	for _, log := range logs {
		if log == nil {
			return nil, status.Error(codes.InvalidArgument, "invalid MCP access log event")
		}

		event := &alsv1.AccessEvent{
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
		}
		record, err := kafkaRecord(event)
		if err != nil {
			return nil, status.Error(codes.InvalidArgument, "invalid MCP access log event")
		}

		records = append(records, record)
	}

	if !r.enqueue(records) {
		return nil, status.Error(codes.Unavailable, "access log queue is full")
	}

	return &alsv1.ReportMCPLogsResponse{}, nil
}

func (r *receiver) receiveHTTP(batch *envoyalsv3.StreamAccessLogsMessage) {
	logs := batch.GetHttpLogs().GetLogEntry()
	for offset := 0; offset < len(logs); offset += accesslog.MaxBatchSize {
		end := min(offset+accesslog.MaxBatchSize, len(logs))
		records := make([]*kgo.Record, 0, end-offset)
		for _, log := range logs[offset:end] {
			request := log.GetRequest()
			common := log.GetCommonProperties()
			namespace := accesslog.RouteNamespace(common.GetRouteName())
			if namespace == "" {
				continue
			}

			path, _, _ := strings.Cut(request.GetPath(), "?")
			response := log.GetResponse()
			detail := response.GetResponseCodeDetails()
			event := &alsv1.AccessEvent{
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
			}
			record, err := kafkaRecord(event)
			if err != nil {
				r.logger.Debug("skip invalid Envoy access log", "error", err)
				continue
			}

			records = append(records, record)
		}

		if len(records) > 0 && !r.enqueue(records) {
			r.logger.Warn("drop Envoy access logs", "count", len(records), "reason", "queue_full")
		}
	}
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
