package errorsx

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"

	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func TestFromErrorAndChain(t *testing.T) {
	if got := FromError(nil); got != nil {
		t.Fatalf("FromError(nil) = %v, want nil", got)
	}

	const rawSecret = "postgres://ingate:secret@127.0.0.1/ingate"
	sanitized := FromError(errors.New(rawSecret))
	if sanitized.HTTPStatus() != http.StatusInternalServerError || sanitized.Reason != ErrInternal.Reason {
		t.Fatalf("FromError(raw) = %v, want 500 INTERNAL_SERVER_ERROR", sanitized)
	}

	body, err := json.Marshal(sanitized)
	if err != nil {
		t.Fatalf("json.Marshal() error = %v", err)
	}

	if strings.Contains(string(body), rawSecret) {
		t.Errorf("serialized error leaked raw secret: %s", body)
	}

	if got := FromError(context.Canceled); got.HTTPStatus() != statusClientClosedRequest {
		t.Errorf("FromError(Canceled) status = %d, want 499", got.HTTPStatus())
	}

	if got := FromError(context.DeadlineExceeded); got.HTTPStatus() != http.StatusGatewayTimeout {
		t.Errorf("FromError(DeadlineExceeded) status = %d, want 504", got.HTTPStatus())
	}

	cause := errors.New("missing row")
	custom := ErrNotFound.WithMessage("%s not found", "gateway").WithMetadata("resource", "gateway").WithCause(cause)
	if !errors.Is(custom, ErrNotFound) || !errors.Is(custom, cause) {
		t.Errorf("WithMessage/WithCause broke errors.Is chain: %v", custom)
	}

	if custom.Message != "gateway not found" || ErrNotFound.Message == custom.Message {
		t.Errorf("custom/global message = %q / %q, want copy without mutating global", custom.Message, ErrNotFound.Message)
	}

	if custom.Metadata["resource"] != "gateway" || len(ErrNotFound.Metadata) != 0 {
		t.Errorf("custom/global metadata = %v / %v, want isolated copy", custom.Metadata, ErrNotFound.Metadata)
	}
}

func TestGRPCStatusIncludesErrorInfo(t *testing.T) {
	cause := errors.New("private sql detail")
	err := ErrNotFound.WithMessage("gateway not found").WithMetadata("resource", "gateway").WithCause(cause)

	st, ok := status.FromError(err)
	if !ok {
		t.Fatal("status.FromError(*Error) ok = false, want true")
	}

	if st.Code() != codes.NotFound || st.Message() != "gateway not found" {
		t.Errorf("GRPCStatus() = (%v, %q), want (NotFound, gateway not found)", st.Code(), st.Message())
	}

	if strings.Contains(st.Message(), cause.Error()) {
		t.Errorf("GRPCStatus() leaked internal cause: %q", st.Message())
	}

	details := st.Details()
	if len(details) != 1 {
		t.Fatalf("GRPCStatus().Details() len = %d, want 1", len(details))
	}

	info, ok := details[0].(*errdetails.ErrorInfo)
	if !ok || info.GetReason() != ErrNotFound.Reason || info.GetMetadata()["resource"] != "gateway" {
		t.Errorf("ErrorInfo = %#v, want reason=NOT_FOUND metadata={resource:gateway}", details[0])
	}

	if got := ErrAlreadyExists.GRPCStatus().Code(); got != codes.AlreadyExists {
		t.Errorf("ErrAlreadyExists gRPC code = %v, want AlreadyExists", got)
	}

	if got := ErrConflict.GRPCStatus().Code(); got != codes.Aborted {
		t.Errorf("ErrConflict gRPC code = %v, want Aborted", got)
	}
}
