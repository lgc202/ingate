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

// modelRequestLogging 从入口校验到响应写回结束记录一次结果。操作名来自路由注册。
// defer 可观察流中断，同时让 net/http 继续处理原有的中断信号。
func modelRequestLogging(
	logger *slog.Logger,
	operation string,
	next http.Handler,
	report AccessLogReporter,
) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		reporting := report != nil && report.Begin()
		var event *alsv1.ModelLog
		if reporting {
			defer report.End()
			event = newModelAccessLog(r)
		}

		record := handler.ModelRequestLog{CaptureUsage: event != nil || logger.Enabled(r.Context(), slog.LevelDebug)}
		ctx := handler.WithModelRequestLog(r.Context(), &record)
		completed := false
		defer func() {
			if !completed {
				record.Reason = "RESPONSE_INTERRUPTED"
				if ctx.Err() != nil {
					record.Reason = errno.ErrRequestCanceled.Reason
				}
			}

			if event != nil && record.Namespace != "" {
				completeModelAccessLog(event, record, !completed)
				report.Enqueue(event)
			} else if reporting {
				report.SkipMissingIdentity()
			}

			logModelRequest(ctx, logger, operation, start, record, !completed)
		}()

		next.ServeHTTP(w, r.WithContext(ctx))
		completed = true
	})
}

func completeModelAccessLog(event *alsv1.ModelLog, record handler.ModelRequestLog, interrupted bool) {
	event.Namespace = record.Namespace
	event.RouteName = record.RouteName
	event.ConsumerName = record.ConsumerName
	event.BackendName = record.BackendName
	event.RequestedModel = accesslog.Truncate(record.RequestedModel, accesslog.MaxModelNameRunes)
	event.UpstreamModel = accesslog.Truncate(record.UpstreamModel, accesslog.MaxModelNameRunes)
	event.Interrupted = interrupted
	event.Reason = record.Reason
	if record.Usage != nil {
		event.InputTokens = record.Usage.InputTokens
		event.OutputTokens = record.Usage.OutputTokens
	}
}

func newModelAccessLog(r *http.Request) *alsv1.ModelLog {
	id, start, ok := parseAccessLogIdentity(r)
	if !ok {
		return nil
	}

	return &alsv1.ModelLog{
		RequestId: id,
		StartTime: timestamppb.New(start),
	}
}

func parseAccessLogIdentity(r *http.Request) (string, time.Time, bool) {
	id := r.Header.Get("X-Request-ID")
	if !accesslog.ValidRequestID(id) {
		return "", time.Time{}, false
	}

	start, err := time.Parse(time.RFC3339Nano, r.Header.Get(accesslog.StartTimeHeader))
	if err != nil {
		return "", time.Time{}, false
	}

	return id, start.Truncate(time.Millisecond), true
}

func logModelRequest(
	ctx context.Context,
	logger *slog.Logger,
	operation string,
	start time.Time,
	record handler.ModelRequestLog,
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

	inputTokens, outputTokens := slog.AnyValue(nil), slog.AnyValue(nil)
	if record.Usage != nil {
		if record.Usage.InputTokens != nil {
			inputTokens = slog.Uint64Value(*record.Usage.InputTokens)
		}

		if record.Usage.OutputTokens != nil {
			outputTokens = slog.Uint64Value(*record.Usage.OutputTokens)
		}
	}

	logger.LogAttrs(ctx, level, "model request",
		slog.String("operation", operation),
		slog.Int("listener_port", int(record.ListenerPort)),
		slog.String("entry", record.EntryName),
		slog.String("route", record.RouteName),
		slog.String("consumer", record.ConsumerName),
		slog.Int("code", record.StatusCode),
		slog.String("reason", record.Reason),
		slog.Bool("interrupted", interrupted),
		slog.Float64("latency", time.Since(start).Seconds()),
		slog.Attr{Key: "input_tokens", Value: inputTokens},
		slog.Attr{Key: "output_tokens", Value: outputTokens},
	)
}
