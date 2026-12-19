// Package core 提供基于 Gin 的泛型请求托管与统一 JSON 响应写入。
package core

import (
	"context"
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/lgc202/ingate/internal/pkg/errorsx"
)

// Validator 由需要跨字段或自定义参数校验的请求结构体可选实现。
type Validator interface {
	Validate() error
}

// HandlerFunc 定义与 HTTP 绑定细节解耦的泛型业务处理函数签名。
type HandlerFunc[T any, R any] func(ctx context.Context, req *T) (R, error)

// BindFunc 将 Gin 请求数据绑定到目标结构体。
type BindFunc func(c *gin.Context, dst any) error

// HandleJSONRequest 绑定 JSON 请求体、执行业务处理并统一写出响应。
func HandleJSONRequest[T any, R any](c *gin.Context, handler HandlerFunc[T, R]) {
	HandleRequest(c, func(c *gin.Context, dst any) error {
		return c.ShouldBindJSON(dst)
	}, handler)
}

// HandleQueryRequest 绑定 URL 查询参数、执行业务处理并统一写出响应。
func HandleQueryRequest[T any, R any](c *gin.Context, handler HandlerFunc[T, R]) {
	HandleRequest(c, func(c *gin.Context, dst any) error {
		return c.ShouldBindQuery(dst)
	}, handler)
}

// HandleUriRequest 绑定路径参数、执行业务处理并统一写出响应。
func HandleUriRequest[T any, R any](c *gin.Context, handler HandlerFunc[T, R]) {
	HandleRequest(c, func(c *gin.Context, dst any) error {
		return c.ShouldBindUri(dst)
	}, handler)
}

// HandleEmptyJSONRequest 校验可选空 JSON 正文（空正文或 `{}`）、执行无参处理并统一写出响应。
func HandleEmptyJSONRequest[R any](c *gin.Context, handler func(ctx context.Context) (R, error)) {
	if c.Request.Body != nil && c.Request.Body != http.NoBody && c.Request.ContentLength != 0 {
		var empty struct{}
		if err := c.ShouldBindJSON(&empty); err != nil {
			WriteResponse(c, nil, bindError(err))
			return
		}
	}

	resp, err := handler(c.Request.Context())
	WriteResponse(c, resp, err)
}

// HandleRequest 统一执行请求绑定、自定义校验、业务调用与响应写入。
func HandleRequest[T any, R any](c *gin.Context, bind BindFunc, handler HandlerFunc[T, R]) {
	var req T
	if err := bind(c, &req); err != nil {
		WriteResponse(c, nil, bindError(err))
		return
	}

	if v, ok := any(&req).(Validator); ok {
		if err := v.Validate(); err != nil {
			WriteResponse(c, nil, errorsx.ErrInvalidArgument.WithCause(err))
			return
		}
	}

	resp, err := handler(c.Request.Context(), &req)
	WriteResponse(c, resp, err)
}

// WriteResponse 统一写出 Gin JSON 响应：err 非空时解析错误并中止，err 为空时返回 200 与数据（nil 写作 {}）。
func WriteResponse(c *gin.Context, data any, err error) {
	if err != nil {
		public := errorsx.FromError(err)
		_ = c.Error(public)
		c.AbortWithStatusJSON(public.HTTPStatus(), public)

		return
	}

	if data == nil {
		c.JSON(http.StatusOK, gin.H{})
		return
	}

	c.JSON(http.StatusOK, data)
}

// WriteNoContent 用于无正文响应（如 DELETE）：err 非空时输出统一错误，err 为空时返回 204 No Content。
func WriteNoContent(c *gin.Context, err error) {
	if err != nil {
		public := errorsx.FromError(err)
		_ = c.Error(public)
		c.AbortWithStatusJSON(public.HTTPStatus(), public)

		return
	}

	c.Status(http.StatusNoContent)
}

func bindError(err error) error {
	if _, tooLarge := errors.AsType[*http.MaxBytesError](err); tooLarge {
		return errorsx.ErrPayloadTooLarge.WithCause(err)
	}

	return errorsx.ErrInvalidArgument.WithCause(err)
}
