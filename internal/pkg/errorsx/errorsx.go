// Package errorsx 提供全仓通用的结构化业务错误类型、基础错误码、HTTP/gRPC 统一转换与降级映射。
//
// 错误响应面向三类受众保持职责分离：
//   - Code / Reason / Metadata：机器可消费的稳定契约（HTTP 状态码 + gRPC Status/ErrorInfo）；
//   - Message：面向开发者、CLI、gRPC 与排障的简短客观英文描述，不含前端 UI 引导语；
//   - cause：仅供服务端日志记录的内部错误链，永不序列化给调用方。
package errorsx

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"

	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// Error 描述对外暴露的稳定业务错误结构，同时支持 HTTP JSON 序列化与 gRPC Status 转换。
type Error struct {
	Code     int               `json:"code"`
	Reason   string            `json:"reason"`
	Message  string            `json:"message"`
	Metadata map[string]string `json:"metadata,omitempty"`
	grpcCode codes.Code
	cause    error
}

// New 创建携带指定 HTTP 状态码、稳定错误码与英文说明的公开错误。
func New(code int, reason, message string) *Error {
	return newWithGRPCCode(code, defaultGRPCCode(code), reason, message)
}

// FromError 将任意 error 解析为可安全返回给客户端的 *Error，不透传未映射的底层错误信息。
func FromError(err error) *Error {
	if err == nil {
		return nil
	}

	if e, ok := errors.AsType[*Error](err); ok {
		return e
	}

	switch {
	case errors.Is(err, context.Canceled):
		return ErrRequestCanceled.WithCause(err)
	case errors.Is(err, context.DeadlineExceeded):
		return ErrDeadlineExceeded.WithCause(err)
	default:
		return ErrInternal.WithCause(err)
	}
}

// Error 返回面向日志与排障的错误文本；对外响应只序列化 Code、Reason、Message 与 Metadata。
func (e *Error) Error() string {
	if e.cause != nil {
		return fmt.Sprintf("code=%d reason=%s message=%s cause=%v", e.Code, e.Reason, e.Message, e.cause)
	}

	return fmt.Sprintf("code=%d reason=%s message=%s", e.Code, e.Reason, e.Message)
}

// HTTPStatus 返回该错误对应的 HTTP 状态码。
func (e *Error) HTTPStatus() int {
	if e.Code == 0 {
		return http.StatusInternalServerError
	}

	return e.Code
}

// GRPCStatus 实现 gRPC 标准错误接口，将状态码与 Reason/Metadata 打包为 errdetails.ErrorInfo。
func (e *Error) GRPCStatus() *status.Status {
	code := e.grpcCode
	if code == codes.OK {
		code = defaultGRPCCode(e.Code)
	}

	st := status.New(code, e.Message)
	detailed, err := st.WithDetails(&errdetails.ErrorInfo{
		Reason:   e.Reason,
		Metadata: maps.Clone(e.Metadata),
	})
	if err != nil {
		return st
	}

	return detailed
}

// Unwrap 返回被包装的底层错误，供 errors.Is/As 链路检查。
func (e *Error) Unwrap() error {
	return e.cause
}

// Is 按状态码与错误原因匹配公开错误定义。
func (e *Error) Is(target error) bool {
	other, ok := target.(*Error)
	if !ok || other == nil {
		return false
	}

	return e.Code == other.Code && e.Reason == other.Reason
}

// WithMessage 返回替换英文描述后的副本（支持可选格式化参数），不修改包级错误常量。
func (e *Error) WithMessage(format string, args ...any) *Error {
	c := e.clone()
	if len(args) == 0 {
		c.Message = format
	} else {
		c.Message = fmt.Sprintf(format, args...)
	}

	return c
}

// WithMetadata 返回附加结构化键值对的副本，不修改包级错误常量或原有 Metadata。
func (e *Error) WithMetadata(key, value string) *Error {
	c := e.clone()
	if c.Metadata == nil {
		c.Metadata = make(map[string]string, 1)
	}

	c.Metadata[key] = value

	return c
}

// WithCause 返回附加底层原因的副本，不修改包级错误常量。
func (e *Error) WithCause(cause error) *Error {
	c := e.clone()
	c.cause = cause

	return c
}

func (e *Error) clone() *Error {
	c := *e
	c.Metadata = maps.Clone(e.Metadata)

	return &c
}

func newWithGRPCCode(httpCode int, grpcCode codes.Code, reason, message string) *Error {
	return &Error{
		Code:     httpCode,
		Reason:   reason,
		Message:  message,
		grpcCode: grpcCode,
	}
}

func defaultGRPCCode(httpCode int) codes.Code {
	switch httpCode {
	case http.StatusBadRequest, http.StatusRequestEntityTooLarge:
		return codes.InvalidArgument
	case http.StatusUnauthorized:
		return codes.Unauthenticated
	case http.StatusForbidden:
		return codes.PermissionDenied
	case http.StatusNotFound:
		return codes.NotFound
	case http.StatusConflict:
		return codes.Aborted
	case http.StatusTooManyRequests:
		return codes.ResourceExhausted
	case statusClientClosedRequest:
		return codes.Canceled
	case http.StatusBadGateway, http.StatusServiceUnavailable:
		return codes.Unavailable
	case http.StatusGatewayTimeout:
		return codes.DeadlineExceeded
	default:
		return codes.Internal
	}
}
