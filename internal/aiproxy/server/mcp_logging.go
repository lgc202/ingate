package server

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	alsv1 "github.com/lgc202/ingate/api/als/v1"
	"github.com/lgc202/ingate/internal/aiproxy/errno"
	"github.com/lgc202/ingate/internal/aiproxy/handler"
	"github.com/lgc202/ingate/internal/pkg/accesslog"
)

// mcpRequestLogging 从入口校验到响应写回结束记录一次 MCP 请求结果。
// defer 可观察流中断，同时让 net/http 继续处理原有的中断信号。
func mcpRequestLogging(
	logger *slog.Logger,
	next http.Handler,
	report AccessLogReporter,
) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		reporting := report != nil && report.Begin()
		var event *alsv1.MCPLog
		if reporting {
			defer report.End()
			event = newMCPAccessLog(r)
		}

		var record handler.MCPRequestLog
		ctx := handler.WithMCPRequestLog(r.Context(), &record)
		completed := false
		defer func() {
			if !completed {
				record.Reason = "RESPONSE_INTERRUPTED"
				if ctx.Err() != nil {
					record.Reason = errno.ErrRequestCanceled.Reason
				}
			}

			if event != nil && record.Namespace != "" {
				completeMCPAccessLog(event, record, !completed)
				report.EnqueueMCP(event)
			} else if reporting {
				report.SkipMissingIdentity()
			}

			logMCPRequest(ctx, logger, r.URL.Path, start, record, !completed)
		}()

		next.ServeHTTP(w, r.WithContext(ctx))
		completed = true
	})
}

func completeMCPAccessLog(event *alsv1.MCPLog, record handler.MCPRequestLog, interrupted bool) {
	event.Namespace = record.Namespace
	event.RouteName = record.RouteName
	event.ConsumerName = record.ConsumerName
	event.BackendName = record.BackendName
	event.McpMethod = accesslog.Truncate(record.MCPMethod, accesslog.MaxMCPMethodRunes)
	event.McpName = accesslog.Truncate(record.MCPName, accesslog.MaxMCPNameRunes)
	event.Interrupted = interrupted
	event.Reason = record.Reason
	if record.StatusCode > 0 {
		event.StatusCode = uint32(record.StatusCode)
	}
}

func newMCPAccessLog(r *http.Request) *alsv1.MCPLog {
	id, start, ok := parseAccessLogIdentity(r)
	if !ok {
		return nil
	}

	return &alsv1.MCPLog{
		RequestId: id,
		StartTime: timestamppb.New(start),
	}
}

func logMCPRequest(
	ctx context.Context,
	logger *slog.Logger,
	path string,
	start time.Time,
	record handler.MCPRequestLog,
	interrupted bool,
) {
	level := slog.LevelDebug
	if record.StatusCode >= http.StatusInternalServerError {
		level = slog.LevelError
	}

	if interrupted && ctx.Err() == nil {
		level = slog.LevelError
	}

	if !logger.Enabled(ctx, level) {
		return
	}

	logger.LogAttrs(ctx, level, "mcp request",
		slog.String("path", path),
		slog.Int("listener_port", int(record.ListenerPort)),
		slog.String("entry", record.EntryName),
		slog.String("route", record.RouteName),
		slog.String("consumer", record.ConsumerName),
		slog.String("mcp_method", record.MCPMethod),
		slog.String("mcp_name", record.MCPName),
		slog.Int("code", record.StatusCode),
		slog.String("reason", record.Reason),
		slog.Bool("interrupted", interrupted),
		slog.Float64("latency", time.Since(start).Seconds()),
	)
}
