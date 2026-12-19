package model

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"time"

	"github.com/lgc202/ingate/internal/dataplane/ai/egress"
	"github.com/lgc202/ingate/internal/dataplane/ai/model/translator"
	"github.com/lgc202/ingate/internal/dataplane/snapshot"
)

var (
	errInvalidEntry         = &httpError{status: http.StatusBadRequest, reason: "INVALID_MODEL_ENTRY", message: "invalid model entry"}
	errUnsupportedEncoding  = &httpError{status: http.StatusUnsupportedMediaType, reason: "MODEL_ENCODING_UNSUPPORTED", message: "compressed model requests are not supported"}
	errRequestTooLarge      = &httpError{status: http.StatusRequestEntityTooLarge, reason: "MODEL_REQUEST_TOO_LARGE", message: "model request body is too large"}
	errRequestReadFailed    = &httpError{status: http.StatusBadRequest, reason: "MODEL_REQUEST_READ_FAILED", message: "cannot read model request body"}
	errInvalidArgument      = &httpError{status: http.StatusBadRequest, reason: "MODEL_INVALID_ARGUMENT", message: "invalid model request"}
	errUnsupportedOperation = &httpError{status: http.StatusBadRequest, reason: "MODEL_OPERATION_UNSUPPORTED", message: "model backend schema does not support this operation"}
	errUnauthorized         = &httpError{status: http.StatusUnauthorized, reason: "MODEL_UNAUTHORIZED", message: "invalid or expired API key"}
	errForbidden            = &httpError{status: http.StatusForbidden, reason: "MODEL_FORBIDDEN", message: "API key is not authorized for this model"}
	errModelNotFound        = &httpError{status: http.StatusNotFound, reason: "MODEL_NOT_FOUND", message: "model is not available at this entry"}
	errUnavailable          = &httpError{status: http.StatusServiceUnavailable, reason: "MODEL_UNAVAILABLE", message: "model service is unavailable"}
	errRateLimitUnavailable = &httpError{status: http.StatusServiceUnavailable, reason: "RATE_LIMIT_UNAVAILABLE", message: "rate limit service is unavailable"}
	errForwardFailed        = &httpError{status: http.StatusBadGateway, reason: "MODEL_FORWARD_FAILED", message: "model forwarding failed"}
	errCanceled             = &httpError{status: egress.StatusClientClosedRequest, reason: "REQUEST_CANCELED", message: "request was canceled"}
	errDeadlineExceeded     = &httpError{status: http.StatusGatewayTimeout, reason: "DEADLINE_EXCEEDED", message: "request deadline exceeded"}
	errInternal             = &httpError{status: http.StatusInternalServerError, reason: "INTERNAL_SERVER_ERROR", message: "internal server error"}
)

type httpError struct {
	status     int
	reason     string
	code       string
	message    string
	retryAfter string
}

func (e *httpError) Error() string {
	return e.reason + ": " + e.message
}

func randomEventID() string {
	var raw [16]byte
	_, _ = rand.Read(raw[:])

	return hex.EncodeToString(raw[:])
}

func readRequestBody(ctx context.Context, w http.ResponseWriter, body io.ReadCloser, limit int64) ([]byte, error) {
	data, err := egress.ReadRequestBody(ctx, w, body, limit)
	if err == nil {
		return data, nil
	}

	switch {
	case errors.Is(err, egress.ErrRequestTooLarge):
		return nil, errRequestTooLarge
	case errors.Is(err, context.DeadlineExceeded):
		return nil, errDeadlineExceeded
	case errors.Is(err, context.Canceled):
		return nil, errCanceled
	default:
		return nil, errRequestReadFailed
	}
}

func writeHTTPError(w http.ResponseWriter, op translator.Operation, record *requestLog, err error) {
	he, ok := errors.AsType[*httpError](err)
	if !ok {
		he = errInternal
	}

	record.statusCode = he.status
	record.reason = he.reason
	if he.retryAfter != "" {
		w.Header().Set("Retry-After", he.retryAfter)
	}

	writeOperationError(w, op, he.status, cmp.Or(he.code, he.reason), he.message)
}

func resolveError(err error) error {
	switch {
	case errors.Is(err, snapshot.ErrConsumerUnauthorized):
		return errUnauthorized
	case errors.Is(err, snapshot.ErrConsumerForbidden):
		return errForbidden
	case errors.Is(err, snapshot.ErrModelRouteNotFound):
		return errModelNotFound
	case errors.Is(err, snapshot.ErrModelBackendUnavailable):
		return errUnavailable
	default:
		return errInternal
	}
}

func logModelRequest(
	ctx context.Context,
	logger *slog.Logger,
	operation string,
	start time.Time,
	record requestLog,
	interrupted bool,
) {
	level := slog.LevelDebug
	if record.statusCode >= http.StatusInternalServerError || (interrupted && ctx.Err() == nil) {
		level = slog.LevelError
	}

	if !logger.Enabled(ctx, level) {
		return
	}

	inputTokens, outputTokens := slog.AnyValue(nil), slog.AnyValue(nil)
	if record.usage != nil {
		if record.usage.InputTokens != nil {
			inputTokens = slog.Uint64Value(*record.usage.InputTokens)
		}

		if record.usage.OutputTokens != nil {
			outputTokens = slog.Uint64Value(*record.usage.OutputTokens)
		}
	}

	logger.LogAttrs(ctx, level, "model request",
		slog.String("operation", operation),
		slog.Int("listener_port", int(record.entry.Port)),
		slog.String("entry", record.entry.HostName),
		slog.String("route", record.routeName),
		slog.String("consumer", record.consumerName),
		slog.String("backend", record.backendName),
		slog.Bool("fallback", record.fallback),
		slog.Uint64("attempts", uint64(record.attemptCount)),
		slog.Int("code", record.statusCode),
		slog.String("reason", record.reason),
		slog.Bool("interrupted", interrupted),
		slog.Float64("latency", time.Since(start).Seconds()),
		slog.Attr{Key: "input_tokens", Value: inputTokens},
		slog.Attr{Key: "output_tokens", Value: outputTokens},
	)
}
