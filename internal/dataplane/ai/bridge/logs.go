package bridge

import (
	"context"
	"fmt"
	"log/slog"
	"sync/atomic"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"

	"github.com/lgc202/ingate/internal/pkg/accesslog"
	alsv1 "github.com/lgc202/ingate/internal/pkg/rpc/gen/als/v1"
)

const (
	logQueueSize     = 4 * accesslog.MaxBatchSize
	logFlushInterval = time.Second
	logReportTimeout = 4 * time.Second
)

type reportEvent struct {
	model *alsv1.ModelLog
	mcp   *alsv1.MCPLog
}

// LogReporter 通过有界内存队列将模型与 MCP 访问日志批量异步发往 edge-als.sock，实现 serve.Runner。
type LogReporter struct {
	modelClient alsv1.ModelLogServiceClient
	mcpClient   alsv1.MCPLogServiceClient
	logger      *slog.Logger

	queue   chan reportEvent
	dropped atomic.Uint64
	missing atomic.Uint64
}

// DialLogs 建立到 edge-als.sock 的 gRPC 连接并返回连接句柄供组合根统一关闭。
func DialLogs(socket string, logger *slog.Logger) (*LogReporter, *grpc.ClientConn, error) {
	conn, err := grpc.NewClient(
		"unix://"+socket,
		grpc.WithTransportCredentials(insecure.NewCredentials()),
	)
	if err != nil {
		return nil, nil, fmt.Errorf("create edge ALS gRPC client: %w", err)
	}

	return NewLogReporter(alsv1.NewModelLogServiceClient(conn), alsv1.NewMCPLogServiceClient(conn), logger), conn, nil
}

// NewLogReporter 使用调用方提供的日志上报客户端构造异步日志桥接器。
func NewLogReporter(
	modelClient alsv1.ModelLogServiceClient,
	mcpClient alsv1.MCPLogServiceClient,
	logger *slog.Logger,
) *LogReporter {
	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}

	return &LogReporter{
		modelClient: modelClient,
		mcpClient:   mcpClient,
		logger:      logger,
		queue:       make(chan reportEvent, logQueueSize),
	}
}

// EnqueueModel 将模型日志放入异步队列；队满直接丢弃，绝不阻塞推理请求。
func (r *LogReporter) EnqueueModel(event *alsv1.ModelLog) {
	if event == nil {
		return
	}

	select {
	case r.queue <- reportEvent{model: event}:
	default:
		r.dropped.Add(1)
	}
}

// EnqueueMCP 将 MCP 日志放入异步队列；队满直接丢弃，绝不阻塞工具调用。
func (r *LogReporter) EnqueueMCP(event *alsv1.MCPLog) {
	if event == nil {
		return
	}

	select {
	case r.queue <- reportEvent{mcp: event}:
	default:
		r.dropped.Add(1)
	}
}

// SkipMissingIdentity 记录因缺少公网 x-request-id 而跳过的日志条数。
func (r *LogReporter) SkipMissingIdentity() {
	r.missing.Add(1)
}

// Run 持续聚批上报模型/MCP 日志至 edge-als.sock，退出时用 context.WithoutCancel 完成末批有界 Flush。
func (r *LogReporter) Run(ctx context.Context) error {
	ticker := time.NewTicker(logFlushInterval)
	defer ticker.Stop()

	var (
		models []*alsv1.ModelLog
		mcps   []*alsv1.MCPLog
	)

	flush := func(flushCtx context.Context) {
		if len(models) > 0 {
			r.sendModels(flushCtx, models)
			models = models[:0]
		}

		if len(mcps) > 0 {
			r.sendMCPs(flushCtx, mcps)
			mcps = mcps[:0]
		}
	}

	for {
		select {
		case <-ctx.Done():
			for {
				select {
				case ev := <-r.queue:
					if ev.model != nil {
						models = append(models, ev.model)
					}

					if ev.mcp != nil {
						mcps = append(mcps, ev.mcp)
					}
				default:
					flushCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), logReportTimeout)
					flush(flushCtx)
					cancel()

					return nil
				}
			}
		case ev := <-r.queue:
			if ev.model != nil {
				models = append(models, ev.model)
			}

			if ev.mcp != nil {
				mcps = append(mcps, ev.mcp)
			}

			if len(models) >= accesslog.MaxBatchSize || len(mcps) >= accesslog.MaxBatchSize {
				flush(ctx)
			}
		case <-ticker.C:
			flush(ctx)
		}
	}
}

func (r *LogReporter) sendModels(ctx context.Context, logs []*alsv1.ModelLog) {
	if r.modelClient == nil {
		return
	}

	callCtx, cancel := context.WithTimeout(ctx, logReportTimeout)
	defer cancel()

	if _, err := r.modelClient.ReportModelLogs(callCtx, &alsv1.ReportModelLogsRequest{Logs: logs}); err != nil {
		r.logger.WarnContext(callCtx, "report model logs to edge failed",
			"count", len(logs), "code", status.Code(err).String())
	}
}

func (r *LogReporter) sendMCPs(ctx context.Context, logs []*alsv1.MCPLog) {
	if r.mcpClient == nil {
		return
	}

	callCtx, cancel := context.WithTimeout(ctx, logReportTimeout)
	defer cancel()

	if _, err := r.mcpClient.ReportMCPLogs(callCtx, &alsv1.ReportMCPLogsRequest{Logs: logs}); err != nil {
		r.logger.WarnContext(callCtx, "report MCP logs to edge failed",
			"count", len(logs), "code", status.Code(err).String())
	}
}
