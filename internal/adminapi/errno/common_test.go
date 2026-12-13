package errno

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"testing"

	kratoserrors "github.com/go-kratos/kratos/v3/errors"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func TestFallbackSanitizesUnmappedErrors(t *testing.T) {
	tests := []struct {
		name       string
		err        error
		wantCode   int32
		wantReason string
		wantMsg    string
		wantGRPC   codes.Code
	}{
		{
			name:       "canceled",
			err:        fmt.Errorf("storage call: %w", context.Canceled),
			wantCode:   499,
			wantReason: "REQUEST_CANCELED",
			wantMsg:    "请求已取消",
			wantGRPC:   codes.Canceled,
		},
		{
			name:       "deadline exceeded",
			err:        fmt.Errorf("storage call: %w", context.DeadlineExceeded),
			wantCode:   http.StatusGatewayTimeout,
			wantReason: "DEADLINE_EXCEEDED",
			wantMsg:    "请求处理超时",
			wantGRPC:   codes.DeadlineExceeded,
		},
		{
			name:       "plain error",
			err:        errors.New("postgres dial 10.0.0.1:5432 refused"),
			wantCode:   http.StatusInternalServerError,
			wantReason: "INTERNAL_SERVER_ERROR",
			wantMsg:    "服务器内部错误",
			wantGRPC:   codes.Internal,
		},
		{
			name:       "downstream kratos error is sanitized",
			err:        kratoserrors.Forbidden("SECRET_REASON", "internal detail").WithMetadata(map[string]string{"dsn": "secret"}),
			wantCode:   http.StatusInternalServerError,
			wantReason: "INTERNAL_SERVER_ERROR",
			wantMsg:    "服务器内部错误",
			wantGRPC:   codes.Internal,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got := Fallback(test.err)
			parsed := kratoserrors.FromError(got)
			if parsed == nil {
				t.Fatalf("Fallback() = %v, want *kratoserrors.Error", got)
			}

			if parsed.Code != test.wantCode || parsed.Reason != test.wantReason || parsed.Message != test.wantMsg {
				t.Errorf("Fallback() = (%d, %q, %q), want (%d, %q, %q)", parsed.Code, parsed.Reason, parsed.Message, test.wantCode, test.wantReason, test.wantMsg)
			}

			if len(parsed.Metadata) != 0 {
				t.Errorf("Fallback() metadata = %v, want empty", parsed.Metadata)
			}

			if !errors.Is(got, test.err) {
				t.Errorf("Fallback() should preserve wrapped cause %v", test.err)
			}

			if grpcCode := status.Code(parsed.GRPCStatus().Err()); grpcCode != test.wantGRPC {
				t.Errorf("GRPCStatus().Code = %v, want %v", grpcCode, test.wantGRPC)
			}
		})
	}
}

func TestFallbackNil(t *testing.T) {
	if got := Fallback(nil); got != nil {
		t.Fatalf("Fallback(nil) = %v, want nil", got)
	}
}

func TestResourceFrom(t *testing.T) {
	mapped := Namespace.From(fmt.Errorf("create: %w", ErrAlreadyExists))
	if parsed := kratoserrors.FromError(mapped); parsed == nil || parsed.Reason != "NAMESPACE_ALREADY_EXISTS" {
		t.Fatalf("Namespace.From(ErrAlreadyExists) = %v, want NAMESPACE_ALREADY_EXISTS", mapped)
	}

	unmapped := Namespace.From(fmt.Errorf("lookup: %w", ErrNotFound))
	if parsed := kratoserrors.FromError(unmapped); parsed == nil || parsed.Reason != "INTERNAL_SERVER_ERROR" {
		t.Fatalf("Namespace.From(ErrNotFound) = %v, want INTERNAL_SERVER_ERROR", unmapped)
	}
}
