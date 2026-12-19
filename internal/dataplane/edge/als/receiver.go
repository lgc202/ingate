// Package als 实现数据面边缘节点的 Envoy ALS 与 AI/MCP 日志接收、有界内存聚批、本地 WAL 兜底与确定性批去重下沉。
package als

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"strings"
	"sync"
	"time"

	envoylogv3 "github.com/envoyproxy/go-control-plane/envoy/data/accesslog/v3"
	envoyalsv3 "github.com/envoyproxy/go-control-plane/envoy/service/accesslog/v3"
	"github.com/nsqio/go-diskqueue"
	"google.golang.org/grpc"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lgc202/ingate/internal/pkg/accesslog"
	alsv1 "github.com/lgc202/ingate/internal/pkg/rpc/gen/als/v1"
)

const (
	defaultBufferSize       = 32_768
	defaultBatchSize        = 5_000
	defaultFlushInterval    = 3 * time.Second
	defaultShutdownFlushTTL = 5 * time.Second
	defaultWALMaxBytes      = 64 << 20
	walSegmentBytes         = 8 << 20
)

// Options 配置边缘日志汇聚与下沉器的批大小、刷新间隔、可选本地 WAL 目录与下游 Sink。
type Options struct {
	Sink          accesslog.Sink
	BufferSize    int
	BatchSize     int
	FlushInterval time.Duration
	WALDir        string
	WALMaxBytes   uint64
	Logger        *slog.Logger
}

// Receiver 同时实现 Envoy AccessLogService、ModelLogService、MCPLogService 与 serve.Runner。
type Receiver struct {
	envoyalsv3.UnimplementedAccessLogServiceServer
	alsv1.UnimplementedModelLogServiceServer
	alsv1.UnimplementedMCPLogServiceServer

	sink          accesslog.Sink
	batchSize     int
	flushInterval time.Duration
	logger        *slog.Logger
	ch            chan *alsv1.AccessEvent

	walMu sync.Mutex
	wal   diskqueue.Interface
}

// NewReceiver 构造边缘日志接收与有界异步下沉器。
func NewReceiver(opts Options) (*Receiver, error) {
	sink := opts.Sink
	if sink == nil {
		sink = accesslog.NoopSink{}
	}

	bufSize := opts.BufferSize
	if bufSize <= 0 {
		bufSize = defaultBufferSize
	}

	batchSize := opts.BatchSize
	if batchSize <= 0 {
		batchSize = defaultBatchSize
	}

	flushInterval := opts.FlushInterval
	if flushInterval <= 0 {
		flushInterval = defaultFlushInterval
	}

	logger := opts.Logger
	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}

	r := &Receiver{
		sink:          sink,
		batchSize:     batchSize,
		flushInterval: flushInterval,
		logger:        logger,
		ch:            make(chan *alsv1.AccessEvent, bufSize),
	}

	if opts.WALDir != "" {
		if err := os.MkdirAll(opts.WALDir, 0o700); err != nil {
			return nil, fmt.Errorf("create access log WAL directory: %w", err)
		}

		maxBytes := opts.WALMaxBytes
		if maxBytes == 0 {
			maxBytes = defaultWALMaxBytes
		}

		segSize := min(maxBytes/4, walSegmentBytes)
		if segSize < 1<<20 {
			segSize = 1 << 20
		}

		r.wal = diskqueue.New("edge-als", opts.WALDir, int64(segSize), 8, 16<<20, 32, time.Second,
			func(level diskqueue.LogLevel, format string, args ...any) {
				if level >= diskqueue.WARN {
					logger.Warn(fmt.Sprintf(format, args...))
				}
			})
	}

	return r, nil
}

// RegisterGRPC 将 Envoy ALS、ModelLog 与 MCPLog 三个 gRPC 服务注册到 edge-als.sock。
func (r *Receiver) RegisterGRPC(registrar grpc.ServiceRegistrar) {
	envoyalsv3.RegisterAccessLogServiceServer(registrar, r)
	alsv1.RegisterModelLogServiceServer(registrar, r)
	alsv1.RegisterMCPLogServiceServer(registrar, r)
}

// StreamAccessLogs 接收 Envoy 公网入口 HTTP ALS 流并异步入队。
func (r *Receiver) StreamAccessLogs(stream envoyalsv3.AccessLogService_StreamAccessLogsServer) error {
	for {
		msg, err := stream.Recv()
		if errors.Is(err, io.EOF) {
			return stream.SendAndClose(&envoyalsv3.StreamAccessLogsResponse{})
		}

		if err != nil {
			return err
		}

		if msg.GetIdentifier() != nil && msg.GetIdentifier().GetLogName() != "" &&
			msg.GetIdentifier().GetLogName() != accesslog.PublicLogName {
			continue
		}

		for _, entry := range msg.GetHttpLogs().GetLogEntry() {
			if evt, ok := buildHTTPEvent(entry); ok {
				r.enqueue(evt)
			}
		}
	}
}

// ReportModelLogs 接收 AI 数据面异步批量上报的模型推理日志。
func (r *Receiver) ReportModelLogs(_ context.Context, req *alsv1.ReportModelLogsRequest) (*alsv1.ReportModelLogsResponse, error) {
	for _, entry := range req.GetLogs() {
		if evt, ok := buildModelEvent(entry); ok {
			r.enqueue(evt)
		}
	}

	return &alsv1.ReportModelLogsResponse{}, nil
}

// ReportMCPLogs 接收 AI 数据面异步批量上报的 MCP 调用日志。
func (r *Receiver) ReportMCPLogs(_ context.Context, req *alsv1.ReportMCPLogsRequest) (*alsv1.ReportMCPLogsResponse, error) {
	for _, entry := range req.GetLogs() {
		if evt, ok := buildMCPEvent(entry); ok {
			r.enqueue(evt)
		}
	}

	return &alsv1.ReportMCPLogsResponse{}, nil
}

// Run 持续聚批刷盘并重放本地 WAL；退出时以 context.WithoutCancel 执行有界末批 Flush，失败则落本地 WAL。
func (r *Receiver) Run(ctx context.Context) error {
	defer func() {
		r.walMu.Lock()
		if r.wal != nil {
			_ = r.wal.Close()
		}

		r.walMu.Unlock()
	}()

	ticker := time.NewTicker(r.flushInterval)
	defer ticker.Stop()

	batch := make([]*alsv1.AccessEvent, 0, r.batchSize)
	for {
		select {
		case <-ctx.Done():
			batch = r.drainChannel(batch)
			flushCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), defaultShutdownFlushTTL)
			r.replayWAL(flushCtx)
			if len(batch) > 0 {
				r.flushBatch(flushCtx, batch)
			}

			cancel()

			return nil
		case evt := <-r.ch:
			batch = append(batch, evt)
			if len(batch) >= r.batchSize {
				r.replayWAL(ctx)
				r.flushBatch(ctx, batch)
				batch = batch[:0]
			}
		case <-ticker.C:
			r.replayWAL(ctx)
			if len(batch) > 0 {
				r.flushBatch(ctx, batch)
				batch = batch[:0]
			}
		}
	}
}

func (r *Receiver) enqueue(evt *alsv1.AccessEvent) {
	select {
	case r.ch <- evt:
	default:
		r.logger.Warn("edge access log buffer full; dropping event", "request_id", evt.GetRequestId())
	}
}

func (r *Receiver) drainChannel(batch []*alsv1.AccessEvent) []*alsv1.AccessEvent {
	for {
		select {
		case evt := <-r.ch:
			batch = append(batch, evt)
		default:
			return batch
		}
	}
}

func (r *Receiver) flushBatch(ctx context.Context, events []*alsv1.AccessEvent) {
	if len(events) == 0 {
		return
	}

	batchID, rawBatch, err := encodeBatch(events)
	if err != nil {
		r.logger.WarnContext(ctx, "encode access log batch failed", "error", err)
		return
	}

	if err := r.sink.WriteBatch(ctx, batchID, events); err != nil {
		r.logger.WarnContext(ctx, "write access log batch failed; spilling to WAL",
			"batch_id", batchID, "count", len(events), "error", err)
		r.spillWAL(rawBatch)
	}
}

func (r *Receiver) spillWAL(rawBatch []byte) {
	r.walMu.Lock()
	defer r.walMu.Unlock()

	if r.wal == nil {
		return
	}

	if err := r.wal.Put(rawBatch); err != nil {
		r.logger.Warn("write access log batch to WAL failed", "error", err)
	}
}

func (r *Receiver) replayWAL(ctx context.Context) {
	r.walMu.Lock()
	wal := r.wal
	r.walMu.Unlock()
	if wal == nil || wal.Depth() == 0 {
		return
	}

	for wal.Depth() > 0 && ctx.Err() == nil {
		select {
		case raw := <-wal.ReadChan():
			batchID, events, err := decodeBatch(raw)
			if err != nil {
				r.logger.WarnContext(ctx, "skip corrupt WAL access log batch", "error", err)
				continue
			}

			if err := r.sink.WriteBatch(ctx, batchID, events); err != nil {
				r.logger.WarnContext(ctx, "replay WAL batch failed; requeueing", "batch_id", batchID, "error", err)
				r.spillWAL(raw)

				return
			}
		default:
			return
		}
	}
}

// encodeBatch 为整批事件生成确定性 batchID（SHA-256），确保 WAL 重放时命中 ClickHouse 块级去重。
func encodeBatch(events []*alsv1.AccessEvent) (string, []byte, error) {
	h := sha256.New()
	var buf []byte
	for _, evt := range events {
		raw, err := proto.Marshal(evt)
		if err != nil {
			return "", nil, err
		}

		lenPrefix := make([]byte, 4)
		binary.BigEndian.PutUint32(lenPrefix, uint32(len(raw)))
		buf = append(buf, lenPrefix...)
		buf = append(buf, raw...)
		_, _ = h.Write(lenPrefix)
		_, _ = h.Write(raw)
	}

	batchID := hex.EncodeToString(h.Sum(nil))
	framed := make([]byte, 0, 2+len(batchID)+len(buf))
	framed = binary.BigEndian.AppendUint16(framed, uint16(len(batchID)))
	framed = append(framed, batchID...)
	framed = append(framed, buf...)

	return batchID, framed, nil
}

func decodeBatch(framed []byte) (string, []*alsv1.AccessEvent, error) {
	if len(framed) < 2 {
		return "", nil, errors.New("truncated WAL batch header")
	}

	idLen := int(binary.BigEndian.Uint16(framed[:2]))
	if len(framed) < 2+idLen {
		return "", nil, errors.New("truncated WAL batch id")
	}

	batchID := string(framed[2 : 2+idLen])
	rest := framed[2+idLen:]
	var events []*alsv1.AccessEvent
	for len(rest) > 0 {
		if len(rest) < 4 {
			return "", nil, errors.New("truncated WAL event length")
		}

		n := int(binary.BigEndian.Uint32(rest[:4]))
		rest = rest[4:]
		if len(rest) < n {
			return "", nil, errors.New("truncated WAL event payload")
		}

		evt := new(alsv1.AccessEvent)
		if err := proto.Unmarshal(rest[:n], evt); err != nil {
			return "", nil, err
		}

		events = append(events, evt)
		rest = rest[n:]
	}

	return batchID, events, nil
}

func buildHTTPEvent(entry *envoylogv3.HTTPAccessLogEntry) (*alsv1.AccessEvent, bool) {
	common := entry.GetCommonProperties()
	namespace := accesslog.RouteNamespace(common.GetRouteName())
	if namespace == "" {
		return nil, false
	}

	request := entry.GetRequest()
	path, _, _ := strings.Cut(request.GetPath(), "?")
	response := entry.GetResponse()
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
			DurationMs:      uint64(max(common.GetDuration().AsDuration().Milliseconds(), 0)),
		}},
	}, true
}

func buildModelEvent(entry *alsv1.ModelLog) (*alsv1.AccessEvent, bool) {
	if entry == nil {
		return nil, false
	}

	return &alsv1.AccessEvent{
		Namespace: entry.GetNamespace(),
		RequestId: entry.GetRequestId(),
		StartTime: normalizedTime(entry.GetStartTime()),
		Payload: &alsv1.AccessEvent_ModelLog{ModelLog: &alsv1.ModelAccessLog{
			RouteName:      accesslog.Truncate(entry.GetRouteName(), 768),
			ConsumerName:   accesslog.Truncate(entry.GetConsumerName(), 253),
			BackendName:    accesslog.Truncate(entry.GetBackendName(), 768),
			RequestedModel: accesslog.Truncate(entry.GetRequestedModel(), accesslog.MaxModelNameRunes),
			UpstreamModel:  accesslog.Truncate(entry.GetUpstreamModel(), accesslog.MaxModelNameRunes),
			InputTokens:    entry.InputTokens,
			OutputTokens:   entry.OutputTokens,
			Interrupted:    entry.GetInterrupted(),
			Reason:         accesslog.Truncate(entry.GetReason(), 64),
			Fallback:       entry.GetFallback(),
			AttemptCount:   entry.GetAttemptCount(),
		}},
	}, true
}

func buildMCPEvent(entry *alsv1.MCPLog) (*alsv1.AccessEvent, bool) {
	if entry == nil {
		return nil, false
	}

	return &alsv1.AccessEvent{
		Namespace: entry.GetNamespace(),
		RequestId: entry.GetRequestId(),
		StartTime: normalizedTime(entry.GetStartTime()),
		Payload: &alsv1.AccessEvent_McpLog{McpLog: &alsv1.MCPAccessLog{
			RouteName:    accesslog.Truncate(entry.GetRouteName(), 768),
			ConsumerName: accesslog.Truncate(entry.GetConsumerName(), 253),
			BackendName:  accesslog.Truncate(entry.GetBackendName(), 768),
			McpMethod:    accesslog.Truncate(entry.GetMcpMethod(), accesslog.MaxMCPMethodRunes),
			McpName:      accesslog.Truncate(entry.GetMcpName(), accesslog.MaxMCPNameRunes),
			Interrupted:  entry.GetInterrupted(),
			Reason:       accesslog.Truncate(entry.GetReason(), 64),
			StatusCode:   entry.GetStatusCode(),
		}},
	}, true
}

func normalizedTime(ts *timestamppb.Timestamp) *timestamppb.Timestamp {
	if !ts.IsValid() {
		return nil
	}

	return timestamppb.New(ts.AsTime().Truncate(time.Millisecond))
}
