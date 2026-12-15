package errno

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"testing"
)

func TestFallbackSanitizesUnmappedErrors(t *testing.T) {
	tests := []struct {
		name       string
		err        error
		wantCode   int
		wantReason string
		wantMsg    string
	}{
		{
			name:       "canceled",
			err:        fmt.Errorf("storage call: %w", context.Canceled),
			wantCode:   499,
			wantReason: "REQUEST_CANCELED",
			wantMsg:    "请求已取消",
		},
		{
			name:       "deadline exceeded",
			err:        fmt.Errorf("storage call: %w", context.DeadlineExceeded),
			wantCode:   http.StatusGatewayTimeout,
			wantReason: "DEADLINE_EXCEEDED",
			wantMsg:    "请求处理超时",
		},
		{
			name:       "plain error",
			err:        errors.New("postgres dial 10.0.0.1:5432 refused"),
			wantCode:   http.StatusInternalServerError,
			wantReason: "INTERNAL_SERVER_ERROR",
			wantMsg:    "服务器内部错误",
		},
		{
			name:       "arbitrary public error is still sanitized by Fallback",
			err:        Forbidden("SECRET_REASON", "internal detail"),
			wantCode:   http.StatusInternalServerError,
			wantReason: "INTERNAL_SERVER_ERROR",
			wantMsg:    "服务器内部错误",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got := Fallback(test.err)
			if got == nil {
				t.Fatalf("Fallback() = nil, want *Error")
			}

			if got.Code != test.wantCode || got.Reason != test.wantReason || got.Message != test.wantMsg {
				t.Errorf("Fallback() = (%d, %q, %q), want (%d, %q, %q)", got.Code, got.Reason, got.Message, test.wantCode, test.wantReason, test.wantMsg)
			}

			if got.GetStatus() != test.wantCode {
				t.Errorf("GetStatus() = %d, want %d", got.GetStatus(), test.wantCode)
			}

			if !errors.Is(got, test.err) {
				t.Errorf("Fallback() should preserve wrapped cause %v", test.err)
			}

			payload, err := json.Marshal(got)
			if err != nil {
				t.Fatalf("Marshal(Error) error = %v", err)
			}

			var decoded map[string]any
			if err := json.Unmarshal(payload, &decoded); err != nil {
				t.Fatalf("Unmarshal(Error) error = %v", err)
			}

			if len(decoded) != 3 {
				t.Errorf("serialized Error fields = %v, want only code/reason/message", decoded)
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
	if got := Namespace.From(nil); got != nil {
		t.Fatalf("Namespace.From(nil) = %v, want nil", got)
	}

	mapped, ok := errors.AsType[*Error](Namespace.From(fmt.Errorf("create: %w", ErrAlreadyExists)))
	if !ok || mapped.Reason != "NAMESPACE_ALREADY_EXISTS" || mapped.GetStatus() != http.StatusConflict {
		t.Fatalf("Namespace.From(ErrAlreadyExists) = %v, want 409 NAMESPACE_ALREADY_EXISTS", mapped)
	}

	unmapped, ok := errors.AsType[*Error](Namespace.From(fmt.Errorf("lookup: %w", ErrNotFound)))
	if !ok || unmapped.Reason != "INTERNAL_SERVER_ERROR" || unmapped.GetStatus() != http.StatusInternalServerError {
		t.Fatalf("Namespace.From(ErrNotFound) = %v, want 500 INTERNAL_SERVER_ERROR", unmapped)
	}
}
