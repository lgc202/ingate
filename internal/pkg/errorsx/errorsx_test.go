package errorsx

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
)

func TestFromError(t *testing.T) {
	if got := FromError(nil); got != nil {
		t.Fatalf("FromError(nil) = %v, want nil", got)
	}

	const rawSecret = "postgres://ingate:secret@127.0.0.1/ingate"
	sanitized := FromError(errors.New(rawSecret))
	if sanitized.GetStatus() != http.StatusInternalServerError || sanitized.Reason != Internal.Reason {
		t.Fatalf("FromError(raw) = %v, want 500 INTERNAL_SERVER_ERROR", sanitized)
	}

	body, err := json.Marshal(sanitized)
	if err != nil {
		t.Fatalf("json.Marshal() error = %v", err)
	}

	if strings.Contains(string(body), rawSecret) {
		t.Errorf("serialized error leaked raw secret: %s", body)
	}

	if got := FromError(context.Canceled); got.GetStatus() != statusClientClosedRequest {
		t.Errorf("FromError(Canceled) status = %d, want 499", got.GetStatus())
	}

	if got := FromError(context.DeadlineExceeded); got.GetStatus() != http.StatusGatewayTimeout {
		t.Errorf("FromError(DeadlineExceeded) status = %d, want 504", got.GetStatus())
	}

	tooLarge := InvalidArgument.WithCause(&http.MaxBytesError{Limit: 1024})
	if got := FromError(tooLarge); got.GetStatus() != http.StatusRequestEntityTooLarge {
		t.Errorf("FromError(wrapped MaxBytesError) status = %d, want 413", got.GetStatus())
	}
}
