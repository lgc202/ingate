package server

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lgc202/ingate/internal/aiproxy/errno"
	"github.com/lgc202/ingate/internal/pkg/accesslog"
)

type requestLog struct {
	report    AccessLogReporter
	started   time.Time
	requestID string
	startTime *timestamppb.Timestamp
}

func beginRequestLog(r *http.Request, report AccessLogReporter) requestLog {
	entry := requestLog{started: time.Now()}
	if report == nil || !report.Begin() {
		return entry
	}

	entry.report = report
	if id, start, ok := parseAccessLogIdentity(r); ok {
		entry.requestID = id
		entry.startTime = timestamppb.New(start)
	}

	return entry
}

func (l requestLog) end() {
	if l.report != nil {
		l.report.End()
	}
}

func (l requestLog) canReport(namespace string) bool {
	if l.report == nil {
		return false
	}

	if l.startTime == nil || namespace == "" {
		l.report.SkipMissingIdentity()

		return false
	}

	return true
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

func interruptionReason(ctx context.Context) string {
	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		return errno.ErrDeadlineExceeded.Reason
	case errors.Is(ctx.Err(), context.Canceled):
		return errno.ErrRequestCanceled.Reason
	default:
		return "RESPONSE_INTERRUPTED"
	}
}

func requestLogLevel(ctx context.Context, status int, interrupted bool) slog.Level {
	if status >= http.StatusInternalServerError || (interrupted && ctx.Err() == nil) {
		return slog.LevelError
	}

	return slog.LevelDebug
}
