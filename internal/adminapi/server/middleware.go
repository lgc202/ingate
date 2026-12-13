package server

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"runtime/debug"
	"strings"
	"time"

	"buf.build/go/protovalidate"
	kratoserrors "github.com/go-kratos/kratos/v3/errors"
	kratosmiddleware "github.com/go-kratos/kratos/v3/middleware"
	"github.com/go-kratos/kratos/v3/middleware/recovery"
	"github.com/go-kratos/kratos/v3/middleware/selector"
	"github.com/go-kratos/kratos/v3/transport"
	"go.opentelemetry.io/otel/trace"
	"google.golang.org/protobuf/proto"

	adminv1 "github.com/lgc202/ingate/api/admin/v1"
	"github.com/lgc202/ingate/internal/adminapi/errno"
	"github.com/lgc202/ingate/internal/adminapi/service"
)

const authorizationHeader = "Authorization"

// newMiddlewareChain 构造 HTTP 与 gRPC 共用的有序入站中间件链。
func newMiddlewareChain(logger *slog.Logger, authentication kratosmiddleware.Middleware) []kratosmiddleware.Middleware {
	return []kratosmiddleware.Middleware{
		requestLogging(logger),
		sanitizeErrors(),
		panicRecovery(logger),
		selector.Server(authentication).Match(requiresAuthentication).Build(),
		validateRequests(),
	}
}

// requestLogging 只记录 RPC 用例完成结果，不读取请求、响应、Header 或完整 URL。
// 成功和 4xx 默认为静默，5xx 保留内部原因供排障。
func requestLogging(logger *slog.Logger) kratosmiddleware.Middleware {
	return func(next kratosmiddleware.Handler) kratosmiddleware.Handler {
		return func(ctx context.Context, req any) (any, error) {
			start := time.Now()
			reply, err := next(ctx, req)

			code := kratoserrors.Code(err)
			level := slog.LevelDebug
			if code >= http.StatusInternalServerError {
				level = slog.LevelError
			}

			if !logger.Enabled(ctx, level) {
				return reply, err
			}

			var kind, operation string
			if info, ok := transport.FromServerContext(ctx); ok {
				kind = info.Kind().String()
				operation = info.Operation()
			}

			attrs := []slog.Attr{
				slog.String("kind", "server"),
				slog.String("component", kind),
				slog.String("operation", operation),
				slog.Int("code", code),
				slog.String("reason", kratoserrors.Reason(err)),
				slog.Float64("latency", time.Since(start).Seconds()),
			}
			if span := trace.SpanContextFromContext(ctx); span.IsValid() {
				attrs = append(attrs,
					slog.String("trace_id", span.TraceID().String()),
					slog.String("span_id", span.SpanID().String()),
				)
			}

			if level == slog.LevelError {
				// 4xx cause 可能含用户输入，只有服务端失败才记录内部错误链。
				attrs = append(attrs, slog.Any("error", err))
			}

			logger.LogAttrs(ctx, level, "server request", attrs...)

			return reply, err
		}
	}
}

func sanitizeErrors() kratosmiddleware.Middleware {
	return func(next kratosmiddleware.Handler) kratosmiddleware.Handler {
		return func(ctx context.Context, req any) (any, error) {
			reply, err := next(ctx, req)
			if err == nil {
				return reply, nil
			}

			if _, ok := errors.AsType[*kratoserrors.Error](err); ok {
				return reply, err
			}

			return nil, errno.Fallback(err)
		}
	}
}

func panicRecovery(logger *slog.Logger) kratosmiddleware.Middleware {
	return recovery.Recovery(
		// Kratos 默认会记录完整请求，在此由组件控制诊断字段。
		recovery.WithLogger(slog.New(slog.DiscardHandler)),
		recovery.WithHandler(func(ctx context.Context, _, value any) error {
			var operation string
			if info, ok := transport.FromServerContext(ctx); ok {
				operation = info.Operation()
			}

			logger.LogAttrs(ctx, slog.LevelError, "server panic recovered",
				slog.String("operation", operation),
				slog.String("panic_type", fmt.Sprintf("%T", value)),
				slog.Any("panic", value),
				slog.String("stack", string(debug.Stack())),
			)

			return errno.Internal
		}),
	)
}

func requiresAuthentication(_ context.Context, operation string) bool {
	return operation != adminv1.OperationAccountServiceLogin
}

// requireSession 校验 Bearer Token，并将已认证账户身份放入请求 Context。
func requireSession(accounts *service.Account) kratosmiddleware.Middleware {
	return func(next kratosmiddleware.Handler) kratosmiddleware.Handler {
		return func(ctx context.Context, req any) (any, error) {
			serverTransport, ok := transport.FromServerContext(ctx)
			if !ok {
				return nil, errno.Fallback(errors.New("server transport not found"))
			}

			token, ok := bearerToken(serverTransport.RequestHeader().Get(authorizationHeader))
			if !ok {
				return nil, toAuthenticationError(service.ErrSessionRequired)
			}

			session, err := accounts.Authenticate(ctx, token)
			if err != nil {
				return nil, toAuthenticationError(err)
			}

			return next(service.WithSession(ctx, session), req)
		}
	}
}

func bearerToken(authorization string) (string, bool) {
	parts := strings.Fields(authorization)
	if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") {
		return "", false
	}

	return parts[1], true
}

func toAuthenticationError(err error) error {
	switch {
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return errno.Fallback(err)
	case errors.Is(err, service.ErrSessionRequired):
		return errno.AuthSessionRequired.WithCause(err)
	case errors.Is(err, service.ErrAuthUnavailable):
		return errno.AuthUnavailable.WithCause(err)
	default:
		return errno.Fallback(err)
	}
}

func validateRequests() kratosmiddleware.Middleware {
	return func(next kratosmiddleware.Handler) kratosmiddleware.Handler {
		return func(ctx context.Context, req any) (any, error) {
			message, ok := req.(proto.Message)
			if !ok {
				return next(ctx, req)
			}

			if err := protovalidate.Validate(message); err != nil {
				if _, ok := errors.AsType[*protovalidate.ValidationError](err); ok {
					return nil, errno.InvalidArgument.WithCause(err)
				}

				return nil, errno.Fallback(fmt.Errorf("validate request contract: %w", err))
			}

			return next(ctx, req)
		}
	}
}
