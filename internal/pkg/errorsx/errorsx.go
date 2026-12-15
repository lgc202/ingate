// Package errorsx 提供全仓通用的结构化 HTTP 业务错误类型与统一降级映射。
package errorsx

import (
	"context"
	"errors"
	"fmt"
	"net/http"
)

const statusClientClosedRequest = 499

// Error 描述对外暴露的稳定业务错误结构，同时携带 HTTP 状态码与内部 cause 供日志排障。
type Error struct {
	Code    int    `json:"code"`
	Reason  string `json:"reason"`
	Message string `json:"message"`
	cause   error
}

// 通用公开错误码定义。
var (
	InvalidArgument  = BadRequest("INVALID_ARGUMENT", "请求参数不合法")
	PayloadTooLarge  = New(http.StatusRequestEntityTooLarge, "INVALID_ARGUMENT", "请求参数不合法")
	RequestCanceled  = New(statusClientClosedRequest, "REQUEST_CANCELED", "请求已取消")
	DeadlineExceeded = GatewayTimeout("DEADLINE_EXCEEDED", "请求处理超时")
	Internal         = InternalServer("INTERNAL_SERVER_ERROR", "服务器内部错误")
)

// New 创建携带指定 HTTP 状态码、稳定错误码与用户提示信息的公开错误。
func New(code int, reason, message string) *Error {
	return &Error{Code: code, Reason: reason, Message: message}
}

// BadRequest 创建 400 参数错误。
func BadRequest(reason, message string) *Error {
	return New(http.StatusBadRequest, reason, message)
}

// Unauthorized 创建 401 未认证错误。
func Unauthorized(reason, message string) *Error {
	return New(http.StatusUnauthorized, reason, message)
}

// Forbidden 创建 403 拒绝访问错误。
func Forbidden(reason, message string) *Error {
	return New(http.StatusForbidden, reason, message)
}

// NotFound 创建 404 资源不存在错误。
func NotFound(reason, message string) *Error {
	return New(http.StatusNotFound, reason, message)
}

// Conflict 创建 409 冲突错误。
func Conflict(reason, message string) *Error {
	return New(http.StatusConflict, reason, message)
}

// InternalServer 创建 500 内部错误。
func InternalServer(reason, message string) *Error {
	return New(http.StatusInternalServerError, reason, message)
}

// ServiceUnavailable 创建 503 服务不可用错误。
func ServiceUnavailable(reason, message string) *Error {
	return New(http.StatusServiceUnavailable, reason, message)
}

// GatewayTimeout 创建 504 网关超时错误。
func GatewayTimeout(reason, message string) *Error {
	return New(http.StatusGatewayTimeout, reason, message)
}

// FromError 将任意 error 解析为可安全返回给客户端的 *Error，不透传未映射的底层错误信息。
func FromError(err error) *Error {
	if err == nil {
		return nil
	}

	if _, tooLarge := errors.AsType[*http.MaxBytesError](err); tooLarge {
		return PayloadTooLarge.WithCause(err)
	}

	if e, ok := errors.AsType[*Error](err); ok {
		return e
	}

	return Fallback(err)
}

// Fallback 只公开取消、超时或固定的内部错误，不透传下游错误的消息。
func Fallback(err error) *Error {
	if err == nil {
		return nil
	}

	switch {
	case errors.Is(err, context.Canceled):
		return RequestCanceled.WithCause(err)
	case errors.Is(err, context.DeadlineExceeded):
		return DeadlineExceeded.WithCause(err)
	default:
		return Internal.WithCause(err)
	}
}

// Error 返回面向日志与排障的错误文本；对外响应只序列化 Code、Reason、Message。
func (e *Error) Error() string {
	if e == nil {
		return ""
	}

	if e.cause != nil {
		return fmt.Sprintf("code=%d reason=%s message=%s cause=%v", e.Code, e.Reason, e.Message, e.cause)
	}

	return fmt.Sprintf("code=%d reason=%s message=%s", e.Code, e.Reason, e.Message)
}

// GetStatus 返回该错误对应的 HTTP 状态码。
func (e *Error) GetStatus() int {
	if e == nil || e.Code == 0 {
		return http.StatusInternalServerError
	}

	return e.Code
}

// Unwrap 返回被包装的底层错误，供 errors.Is/As 链路检查。
func (e *Error) Unwrap() error {
	if e == nil {
		return nil
	}

	return e.cause
}

// Is 按状态码与错误原因匹配公开错误定义。
func (e *Error) Is(target error) bool {
	other, ok := target.(*Error)
	if !ok || e == nil || other == nil {
		return false
	}

	return e.Code == other.Code && e.Reason == other.Reason
}

// WithCause 返回附加底层原因的副本，不修改包级错误常量。
func (e *Error) WithCause(cause error) *Error {
	if e == nil {
		return nil
	}

	copied := *e
	copied.cause = cause

	return &copied
}
