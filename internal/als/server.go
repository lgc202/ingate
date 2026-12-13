package als

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"runtime/debug"

	envoyalsv3 "github.com/envoyproxy/go-control-plane/envoy/service/accesslog/v3"
	"github.com/grpc-ecosystem/go-grpc-middleware/v2/interceptors/recovery"
	"github.com/twmb/franz-go/pkg/kgo"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	alsv1 "github.com/lgc202/ingate/api/als/v1"
	"github.com/lgc202/ingate/internal/pkg/accesslog"
)

type receiver struct {
	envoyalsv3.UnimplementedAccessLogServiceServer
	alsv1.UnimplementedModelLogServiceServer
	alsv1.UnimplementedMCPLogServiceServer

	buffer *memoryBuffer
	logger *slog.Logger
}

func newServer(buffer *memoryBuffer, logger *slog.Logger) *grpc.Server {
	server := grpc.NewServer(serverOptions(logger)...)
	handler := &receiver{buffer: buffer, logger: logger}
	envoyalsv3.RegisterAccessLogServiceServer(server, handler)
	alsv1.RegisterModelLogServiceServer(server, handler)
	alsv1.RegisterMCPLogServiceServer(server, handler)

	return server
}

func serverOptions(logger *slog.Logger) []grpc.ServerOption {
	recoverPanic := recovery.WithRecoveryHandlerContext(func(ctx context.Context, value any) error {
		logger.ErrorContext(ctx, "ALS handler panicked", "panic", value, "stack", string(debug.Stack()))

		return status.Error(codes.Internal, "access log service internal error")
	})

	return []grpc.ServerOption{
		grpc.UnaryInterceptor(recovery.UnaryServerInterceptor(recoverPanic)),
		grpc.StreamInterceptor(recovery.StreamServerInterceptor(recoverPanic)),
	}
}

// StreamAccessLogs 接收公网 Envoy 上报。协议没有逐批持久化应答。
func (r *receiver) StreamAccessLogs(stream envoyalsv3.AccessLogService_StreamAccessLogsServer) error {
	for first := true; ; first = false {
		batch, err := stream.Recv()
		if errors.Is(err, io.EOF) {
			return nil
		}

		if err != nil {
			return err
		}

		if first && batch.GetIdentifier().GetLogName() != accesslog.PublicLogName {
			return status.Error(codes.InvalidArgument, "invalid Envoy access log stream")
		}

		r.receiveHTTP(batch)
	}
}

// ReportModelLogs 原子接收整批模型日志，缓冲区满时返回 Unavailable。
func (r *receiver) ReportModelLogs(_ context.Context, request *alsv1.ReportModelLogsRequest) (*alsv1.ReportModelLogsResponse, error) {
	if err := enqueueBatch(r.buffer, request.GetLogs(), "model", buildModelEvent); err != nil {
		return nil, err
	}

	return &alsv1.ReportModelLogsResponse{}, nil
}

// ReportMCPLogs 原子接收整批 MCP 日志，缓冲区满时返回 Unavailable。
func (r *receiver) ReportMCPLogs(_ context.Context, request *alsv1.ReportMCPLogsRequest) (*alsv1.ReportMCPLogsResponse, error) {
	if err := enqueueBatch(r.buffer, request.GetLogs(), "MCP", buildMCPEvent); err != nil {
		return nil, err
	}

	return &alsv1.ReportMCPLogsResponse{}, nil
}

func (r *receiver) receiveHTTP(batch *envoyalsv3.StreamAccessLogsMessage) {
	logs := batch.GetHttpLogs().GetLogEntry()
	for offset := 0; offset < len(logs); offset += accesslog.MaxBatchSize {
		end := min(offset+accesslog.MaxBatchSize, len(logs))
		records := make([]*kgo.Record, 0, end-offset)
		for _, entry := range logs[offset:end] {
			event, ok := buildHTTPEvent(entry)
			if !ok {
				continue
			}

			record, err := kafkaRecord(event)
			if err != nil {
				r.logger.Debug("skip invalid Envoy access log", "error", err)
				continue
			}

			records = append(records, record)
		}

		if len(records) > 0 && !r.buffer.enqueue(records) {
			r.logger.Warn("drop Envoy access logs", "count", len(records), "reason", "queue_full")
		}
	}
}

func enqueueBatch[T any](buffer *memoryBuffer, items []T, kind string, build func(T) (*alsv1.AccessEvent, bool)) error {
	if len(items) == 0 || len(items) > accesslog.MaxBatchSize {
		return status.Errorf(codes.InvalidArgument, "invalid %s access log batch size", kind)
	}

	records := make([]*kgo.Record, 0, len(items))
	for _, item := range items {
		event, ok := build(item)
		if !ok {
			return status.Errorf(codes.InvalidArgument, "invalid %s access log event", kind)
		}

		record, err := kafkaRecord(event)
		if err != nil {
			return status.Errorf(codes.InvalidArgument, "invalid %s access log event", kind)
		}

		records = append(records, record)
	}

	if !buffer.enqueue(records) {
		return status.Error(codes.Unavailable, "access log queue is full")
	}

	return nil
}
