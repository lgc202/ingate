package aiproxy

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
	queueSize     = 4 * accesslog.MaxBatchSize
	flushInterval = time.Second
	reportTimeout = 4 * time.Second
)

// accessLogSink 是 model 与 mcp 代理共用的异步访问日志上报接口。
type accessLogSink interface {
	EnqueueModel(*alsv1.ModelLog)
	EnqueueMCP(*alsv1.MCPLog)
	SkipMissingIdentity()
}

// accessLogReporter 通过有界队列和单个后台协程，将模型和 MCP 访问日志批量发往本机 ALS。
// 队列满或上报失败时直接丢弃并计入统计，绝不阻塞业务请求；由 app.go 在 HTTP 排空后调用 Close。
type accessLogReporter struct {
	conn        *grpc.ClientConn
	modelClient alsv1.ModelLogServiceClient
	mcpClient   alsv1.MCPLogServiceClient
	logger      *slog.Logger

	queue   chan reportEvent
	stop    chan struct{}
	done    chan struct{}
	cancel  context.CancelFunc
	closed  atomic.Bool
	dropped atomic.Uint64
	missing atomic.Uint64
}

type reportEvent struct {
	model *alsv1.ModelLog
	mcp   *alsv1.MCPLog
}

func newAccessLogReporter(ctx context.Context, socket string, logger *slog.Logger) (*accessLogReporter, error) {
	conn, err := grpc.NewClient(
		"unix://"+socket,
		grpc.WithTransportCredentials(insecure.NewCredentials()),
	)
	if err != nil {
		return nil, fmt.Errorf("create ALS client: %w", err)
	}

	return startAccessLogReporter(
		ctx,
		conn,
		alsv1.NewModelLogServiceClient(conn),
		alsv1.NewMCPLogServiceClient(conn),
		logger,
	), nil
}

func startAccessLogReporter(
	ctx context.Context,
	conn *grpc.ClientConn,
	modelClient alsv1.ModelLogServiceClient,
	mcpClient alsv1.MCPLogServiceClient,
	logger *slog.Logger,
) *accessLogReporter {
	// 脱离父 Context 取消，确保 HTTP 停机排空期间仍可上报，由 Close 统一取消。
	runCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	r := &accessLogReporter{
		conn:        conn,
		modelClient: modelClient,
		mcpClient:   mcpClient,
		logger:      logger,
		queue:       make(chan reportEvent, queueSize),
		stop:        make(chan struct{}),
		done:        make(chan struct{}),
		cancel:      cancel,
	}
	go r.run(runCtx)

	return r
}

// EnqueueModel 将模型日志放入异步队列；队列满或已关闭时立即返回并计入丢弃。
func (r *accessLogReporter) EnqueueModel(event *alsv1.ModelLog) {
	r.enqueue(reportEvent{model: event})
}

// EnqueueMCP 将 MCP 日志放入异步队列；队列满或已关闭时立即返回并计入丢弃。
func (r *accessLogReporter) EnqueueMCP(event *alsv1.MCPLog) {
	r.enqueue(reportEvent{mcp: event})
}

// SkipMissingIdentity 记录因缺少公网请求标识而跳过上报的次数。
func (r *accessLogReporter) SkipMissingIdentity() {
	r.missing.Add(1)
}

// Close 停止新日志入队，限时排空队列中的剩余日志并关闭 gRPC 连接。
func (r *accessLogReporter) Close() error {
	if !r.closed.CompareAndSwap(false, true) {
		return nil
	}

	close(r.stop)
	defer r.cancel()

	timer := time.NewTimer(reportTimeout)
	defer timer.Stop()
	select {
	case <-r.done:
	case <-timer.C:
		r.cancel()
		<-r.done
	}

	if r.conn == nil {
		return nil
	}

	return r.conn.Close()
}

func (r *accessLogReporter) enqueue(event reportEvent) {
	if r.closed.Load() {
		return
	}

	select {
	case r.queue <- event:
	default:
		r.dropped.Add(1)
	}
}

// run 持续聚合日志：单类攒满 MaxBatchSize 立即发，否则在有待发日志时按 flushInterval 定时发；
// 空闲时不启动定时器，收到 stop 后排空退出。
func (r *accessLogReporter) run(ctx context.Context) {
	defer close(r.done)
	defer r.logDropped()

	flushTimer := time.NewTimer(flushInterval)
	flushTimer.Stop()
	timerActive := false
	defer flushTimer.Stop()

	modelBatch := make([]*alsv1.ModelLog, 0, accesslog.MaxBatchSize)
	mcpBatch := make([]*alsv1.MCPLog, 0, accesslog.MaxBatchSize)
	for {
		hasPending := len(modelBatch) > 0 || len(mcpBatch) > 0
		if hasPending && !timerActive {
			flushTimer.Reset(flushInterval)
			timerActive = true
		} else if !hasPending && timerActive {
			flushTimer.Stop()
			timerActive = false
		}

		var flushCh <-chan time.Time
		if timerActive {
			flushCh = flushTimer.C
		}

		select {
		case event := <-r.queue:
			modelBatch, mcpBatch = r.appendEvent(ctx, event, modelBatch, mcpBatch)
		case <-flushCh:
			timerActive = false
			modelBatch = r.flushModels(ctx, modelBatch)
			mcpBatch = r.flushMCP(ctx, mcpBatch)
			r.logDropped()
		case <-r.stop:
			r.drain(ctx, modelBatch, mcpBatch)
			return
		}
	}
}

func (r *accessLogReporter) drain(ctx context.Context, modelBatch []*alsv1.ModelLog, mcpBatch []*alsv1.MCPLog) {
	for {
		select {
		case <-ctx.Done():
			r.dropped.Add(uint64(len(modelBatch) + len(mcpBatch) + len(r.queue)))
			return
		case event := <-r.queue:
			modelBatch, mcpBatch = r.appendEvent(ctx, event, modelBatch, mcpBatch)
		default:
			r.flushModels(ctx, modelBatch)
			r.flushMCP(ctx, mcpBatch)

			return
		}
	}
}

func (r *accessLogReporter) appendEvent(
	ctx context.Context,
	event reportEvent,
	modelBatch []*alsv1.ModelLog,
	mcpBatch []*alsv1.MCPLog,
) ([]*alsv1.ModelLog, []*alsv1.MCPLog) {
	if event.model != nil {
		modelBatch = append(modelBatch, event.model)
		if len(modelBatch) == cap(modelBatch) {
			modelBatch = r.flushModels(ctx, modelBatch)
		}
	}

	if event.mcp != nil {
		mcpBatch = append(mcpBatch, event.mcp)
		if len(mcpBatch) == cap(mcpBatch) {
			mcpBatch = r.flushMCP(ctx, mcpBatch)
		}
	}

	return modelBatch, mcpBatch
}

func (r *accessLogReporter) flushModels(ctx context.Context, batch []*alsv1.ModelLog) []*alsv1.ModelLog {
	if len(batch) == 0 {
		return batch
	}

	sendCtx, cancel := context.WithTimeout(ctx, reportTimeout)
	defer cancel()

	_, err := r.modelClient.ReportModelLogs(sendCtx, &alsv1.ReportModelLogsRequest{Logs: batch})
	r.recordSendError("Model", len(batch), err)
	clear(batch)

	return batch[:0]
}

func (r *accessLogReporter) flushMCP(ctx context.Context, batch []*alsv1.MCPLog) []*alsv1.MCPLog {
	if len(batch) == 0 {
		return batch
	}

	sendCtx, cancel := context.WithTimeout(ctx, reportTimeout)
	defer cancel()

	_, err := r.mcpClient.ReportMCPLogs(sendCtx, &alsv1.ReportMCPLogsRequest{Logs: batch})
	r.recordSendError("MCP", len(batch), err)
	clear(batch)

	return batch[:0]
}

func (r *accessLogReporter) recordSendError(kind string, count int, err error) {
	if err == nil {
		return
	}

	r.dropped.Add(uint64(count))
	r.logger.Warn("send access log batch", "kind", kind, "code", status.Code(err).String(), "count", count)
}

func (r *accessLogReporter) logDropped() {
	if count := r.missing.Swap(0); count != 0 {
		r.logger.Warn("drop access logs", "reason", "missing_request_identity", "count", count)
	}

	if count := r.dropped.Swap(0); count != 0 {
		r.logger.Warn("drop access logs", "count", count)
	}
}
