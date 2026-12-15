package errorsx

import (
	"net/http"

	"google.golang.org/grpc/codes"
)

const statusClientClosedRequest = 499

// 全仓通用的基础业务错误码。
var (
	ErrInvalidArgument    = New(http.StatusBadRequest, "INVALID_ARGUMENT", "invalid argument")
	ErrPayloadTooLarge    = New(http.StatusRequestEntityTooLarge, "PAYLOAD_TOO_LARGE", "request payload too large")
	ErrUnauthorized       = New(http.StatusUnauthorized, "UNAUTHORIZED", "authentication required")
	ErrForbidden          = New(http.StatusForbidden, "FORBIDDEN", "permission denied")
	ErrNotFound           = New(http.StatusNotFound, "NOT_FOUND", "resource not found")
	ErrAlreadyExists      = newWithGRPCCode(http.StatusConflict, codes.AlreadyExists, "ALREADY_EXISTS", "resource already exists")
	ErrConflict           = newWithGRPCCode(http.StatusConflict, codes.Aborted, "CONFLICT", "resource version conflict")
	ErrRequestCanceled    = New(statusClientClosedRequest, "REQUEST_CANCELED", "request canceled")
	ErrInternal           = New(http.StatusInternalServerError, "INTERNAL_SERVER_ERROR", "internal server error")
	ErrServiceUnavailable = New(http.StatusServiceUnavailable, "SERVICE_UNAVAILABLE", "service unavailable")
	ErrDeadlineExceeded   = New(http.StatusGatewayTimeout, "DEADLINE_EXCEEDED", "request deadline exceeded")
)
