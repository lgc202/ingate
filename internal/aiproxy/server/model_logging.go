package server

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"github.com/lgc202/ingate/internal/aiproxy/errno"
	"github.com/lgc202/ingate/internal/aiproxy/handler"
)

// modelRequestLogging 从入口校验到响应写回结束记录一次结果。操作名来自路由注册。
// defer 可观察流中断，同时让 net/http 继续处理原有的中断信号。
func modelRequestLogging(logger *slog.Logger, operation string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		record := handler.ModelRequestLog{}
		ctx := handler.WithModelRequestLog(r.Context(), &record)
		completed := false
		defer func() {
			logModelRequest(ctx, logger, operation, start, record, !completed)
		}()

		next.ServeHTTP(w, r.WithContext(ctx))
		completed = true
	})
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

	if interrupted {
		record.Reason = "RESPONSE_INTERRUPTED"
		if ctx.Err() == nil {
			level = slog.LevelError
		} else {
			record.Reason = errno.ErrRequestCanceled.Reason
		}
	}

	if !logger.Enabled(ctx, level) {
		return
	}

	inputTokens, outputTokens := slog.AnyValue(nil), slog.AnyValue(nil)
	if record.Usage != nil {
		inputTokens = slog.Uint64Value(record.Usage.InputTokens)
		outputTokens = slog.Uint64Value(record.Usage.OutputTokens)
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
