// Package accessreport 将 AI Proxy 模型与 MCP 详情异步发送至本地 ALS。
package accessreport

import (
	"context"
	"fmt"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"

	alsv1 "github.com/lgc202/ingate/api/als/v1"
	"github.com/lgc202/ingate/internal/pkg/accesslog"
)

const (
	queueSize     = 4 * accesslog.MaxBatchSize
	flushInterval = time.Second
	reportTimeout = 4 * time.Second
	retryPolicy   = `{"methodConfig":[{"name":[{"service":"als.v1.ModelLogService","method":"ReportModelLogs"},{"service":"als.v1.MCPLogService","method":"ReportMCPLogs"}],
		"retryPolicy":{"maxAttempts":2,"initialBackoff":"0.2s","maxBackoff":"0.2s",
		"backoffMultiplier":1,"retryableStatusCodes":["UNAVAILABLE"]}}]}`
)

// Reporter 拥有一个有界队列与一个发送协程。
type Reporter struct {
	connection      *grpc.ClientConn
	client          alsv1.ModelLogServiceClient
	mcpClient       alsv1.MCPLogServiceClient
	queue           chan reportEvent
	stop            chan struct{}
	done            chan struct{}
	cancel          context.CancelFunc
	mu              sync.Mutex
	activeHandlers  int
	closing         bool
	handlersDone    chan struct{}
	dropped         atomic.Uint64
	missingIdentity atomic.Uint64
	logger          *slog.Logger
}

type reportEvent struct {
	model *alsv1.ModelLog
	mcp   *alsv1.MCPLog
}

// New 创建 ALS 客户端和有界队列。
func New(socket string, logger *slog.Logger) (*Reporter, error) {
	connection, err := grpc.NewClient(
		"unix://"+socket,
		grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithDefaultServiceConfig(retryPolicy),
		grpc.WithDefaultCallOptions(grpc.MaxRetryRPCBufferSize(1<<20)),
	)
	if err != nil {
		return nil, fmt.Errorf("create ALS client: %w", err)
	}

	return &Reporter{
		connection:   connection,
		client:       alsv1.NewModelLogServiceClient(connection),
		mcpClient:    alsv1.NewMCPLogServiceClient(connection),
		queue:        make(chan reportEvent, queueSize),
		stop:         make(chan struct{}),
		done:         make(chan struct{}),
		handlersDone: make(chan struct{}),
		logger:       logger,
	}, nil
}

// Start 启动发送协程。HTTP 服务停止接收请求后由 Close 限时排空队列。
func (r *Reporter) Start(ctx context.Context) {
	// 组件 Context 取消时 HTTP 仍可能在结束请求，发送协程由 Close 单独取消。
	ctx, r.cancel = context.WithCancel(context.WithoutCancel(ctx))
	go r.run(ctx)
}

// Begin 记录尚未生成最终日志的请求。调用方在提交日志后调用 End。
func (r *Reporter) Begin() bool {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.closing {
		return false
	}

	r.activeHandlers++

	return true
}

// End 表示请求的最终记录已交给上报队列。
func (r *Reporter) End() {
	r.mu.Lock()
	defer r.mu.Unlock()

	r.activeHandlers--
	if r.closing && r.activeHandlers == 0 {
		close(r.handlersDone)
	}
}

// Enqueue 移交模型日志记录所有权。队列满时计入丢弃数量，始终立即返回。
func (r *Reporter) Enqueue(event *alsv1.ModelLog) {
	r.enqueue(reportEvent{model: event})
}

// EnqueueMCP 移交 MCP 日志记录所有权。队列满时计入丢弃数量，始终立即返回。
func (r *Reporter) EnqueueMCP(event *alsv1.MCPLog) {
	r.enqueue(reportEvent{mcp: event})
}

// SkipMissingIdentity 记录因缺少公网请求标识而无法关联的访问日志。
func (r *Reporter) SkipMissingIdentity() {
	r.missingIdentity.Add(1)
}

// Close 在有界时间内排空剩余记录。由持有 Reporter 的组件调用一次。
func (r *Reporter) Close() error {
	r.mu.Lock()
	r.closing = true
	if r.activeHandlers == 0 {
		close(r.handlersDone)
	}

	r.mu.Unlock()

	// 强制关闭 HTTP 连接时，处理器仍可能正在写入流中断的最终记录。
	shutdown, cancel := context.WithTimeout(context.Background(), reportTimeout)
	defer cancel()
	select {
	case <-r.handlersDone:
	case <-shutdown.Done():
		r.logger.Warn("stop waiting for access logs from active requests")
	}

	r.mu.Lock()
	close(r.stop)
	r.mu.Unlock()

	defer r.cancel()
	select {
	case <-r.done:
	case <-shutdown.Done():
		r.cancel()
		<-r.done
	}

	return r.connection.Close()
}

func (r *Reporter) enqueue(event reportEvent) {
	r.mu.Lock()
	defer r.mu.Unlock()

	select {
	case <-r.stop:
		return
	default:
	}

	select {
	case r.queue <- event:
	default:
		r.dropped.Add(1)
	}
}

func (r *Reporter) run(ctx context.Context) {
	defer close(r.done)
	defer r.logDropped()
	ticker := time.NewTicker(flushInterval)
	defer ticker.Stop()

	modelBatch := make([]*alsv1.ModelLog, 0, accesslog.MaxBatchSize)
	mcpBatch := make([]*alsv1.MCPLog, 0, accesslog.MaxBatchSize)
	for {
		select {
		case event := <-r.queue:
			modelBatch, mcpBatch = r.appendEvent(ctx, event, modelBatch, mcpBatch)
		case <-ticker.C:
			modelBatch = r.flushModels(ctx, modelBatch)
			mcpBatch = r.flushMCP(ctx, mcpBatch)
			r.logDropped()
		case <-r.stop:
			r.drain(ctx, modelBatch, mcpBatch)
			return
		}
	}
}

func (r *Reporter) drain(ctx context.Context, modelBatch []*alsv1.ModelLog, mcpBatch []*alsv1.MCPLog) {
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

func (r *Reporter) appendEvent(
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

func (r *Reporter) flushModels(ctx context.Context, batch []*alsv1.ModelLog) []*alsv1.ModelLog {
	if len(batch) == 0 {
		return batch
	}

	sendCtx, cancel := context.WithTimeout(ctx, reportTimeout)
	defer cancel()
	if _, err := r.client.ReportModelLogs(sendCtx, &alsv1.ReportModelLogsRequest{Logs: batch}); err != nil {
		r.dropped.Add(uint64(len(batch)))
		r.logger.Warn("send model access log batch", "code", status.Code(err).String(), "count", len(batch))
	}

	clear(batch)

	return batch[:0]
}

func (r *Reporter) flushMCP(ctx context.Context, batch []*alsv1.MCPLog) []*alsv1.MCPLog {
	if len(batch) == 0 {
		return batch
	}

	sendCtx, cancel := context.WithTimeout(ctx, reportTimeout)
	defer cancel()
	if _, err := r.mcpClient.ReportMCPLogs(sendCtx, &alsv1.ReportMCPLogsRequest{Logs: batch}); err != nil {
		r.dropped.Add(uint64(len(batch)))
		r.logger.Warn("send MCP access log batch", "code", status.Code(err).String(), "count", len(batch))
	}

	clear(batch)

	return batch[:0]
}

func (r *Reporter) logDropped() {
	if count := r.missingIdentity.Swap(0); count != 0 {
		r.logger.Warn("drop access logs", "reason", "missing_request_identity", "count", count)
	}

	if count := r.dropped.Swap(0); count != 0 {
		r.logger.Warn("drop access logs", "count", count)
	}
}
