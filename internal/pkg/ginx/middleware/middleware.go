// Package middleware 提供基于 Gin 的通用基础设施中间件（日志、恢复、超时、请求体限制与 JSON 媒体类型校验）。
package middleware

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"runtime/debug"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	sloggin "github.com/samber/slog-gin"

	"github.com/lgc202/ingate/internal/pkg/errorsx"
	"github.com/lgc202/ingate/internal/pkg/ginx/core"
)

// DefaultMaxBodyBytes 是默认的单次请求体字节上限（2 MiB）。
const DefaultMaxBodyBytes int64 = 2 << 20

// Logger 基于 slog-gin 输出结构化请求日志：2xx/4xx 仅在 Debug 级别记录，5xx 按 Error 级别记录内部错误链。
// 禁用请求/响应正文与请求头采集，并避免在 4xx 日志中输出可能含用户输入的内部 cause。
func Logger(logger *slog.Logger) gin.HandlerFunc {
	return sloggin.NewWithConfig(logger, sloggin.Config{
		DefaultLevel:     slog.LevelDebug,
		ClientErrorLevel: slog.LevelDebug,
		ServerErrorLevel: slog.LevelError,
		WithRequestID:    true,
		WithClientIP:     true,
		WithTraceID:      true,
		WithSpanID:       true,
		WithCustomMessage: func(c *gin.Context) string {
			if c.Writer.Status() >= http.StatusInternalServerError {
				if last := c.Errors.Last(); last != nil {
					return last.Error()
				}
			}

			return "server request"
		},
	})
}

// Recovery 复用 Gin 内置 CustomRecoveryWithWriter 捕获 panic 与连接中断，仅用 slog 记录堆栈而不泄露请求正文。
func Recovery(logger *slog.Logger) gin.HandlerFunc {
	return gin.CustomRecoveryWithWriter(io.Discard, func(c *gin.Context, recovered any) {
		logger.LogAttrs(c.Request.Context(), slog.LevelError, "server panic recovered",
			slog.String("operation", c.FullPath()),
			slog.String("panic_type", fmt.Sprintf("%T", recovered)),
			slog.Any("panic", recovered),
			slog.String("stack", string(debug.Stack())),
		)
		core.WriteResponse(c, nil, errorsx.ErrInternal)
	})
}

// Timeout 为下游 Context 附加单次请求截止时间，不引入额外 goroutine 与响应缓冲竞争。
func Timeout(timeout time.Duration) gin.HandlerFunc {
	return func(c *gin.Context) {
		if timeout <= 0 {
			c.Next()
			return
		}

		ctx, cancel := context.WithTimeout(c.Request.Context(), timeout)
		defer cancel()

		c.Request = c.Request.WithContext(ctx)
		c.Next()
	}
}

// MaxBodySize 使用标准库 http.MaxBytesReader 限制单次 HTTP 请求体最大字节数。
func MaxBodySize(limit int64) gin.HandlerFunc {
	return func(c *gin.Context) {
		if limit > 0 && c.Request.Body != nil {
			c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, limit)
		}

		c.Next()
	}
}

// RequireJSON 要求携带请求体或显式声明 Content-Type 的请求使用 JSON 媒体类型。
func RequireJSON() gin.HandlerFunc {
	return func(c *gin.Context) {
		r := c.Request
		contentType := r.Header.Get("Content-Type")
		hasBody := r.Body != nil && r.Body != http.NoBody && r.ContentLength != 0

		if contentType == "" {
			if hasBody {
				core.WriteResponse(c, nil, errorsx.ErrInvalidArgument.WithCause(errors.New("missing Content-Type")))
				return
			}

			c.Next()

			return
		}

		mediaType, _, err := mime.ParseMediaType(contentType)
		if err != nil {
			core.WriteResponse(c, nil, errorsx.ErrInvalidArgument.WithCause(err))
			return
		}

		_, subtype, _ := strings.Cut(mediaType, "/")
		if subtype != "json" {
			core.WriteResponse(c, nil, errorsx.ErrInvalidArgument.WithCause(fmt.Errorf("unsupported media type %q", mediaType)))
			return
		}

		c.Next()
	}
}
