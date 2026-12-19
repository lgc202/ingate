package stdout_test

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lgc202/ingate/internal/pkg/accesslog/stdout"
	alsv1 "github.com/lgc202/ingate/internal/pkg/rpc/gen/als/v1"
)

func TestStdoutSinkWritesJSONLines(t *testing.T) {
	event := &alsv1.AccessEvent{
		Namespace: "dev",
		RequestId: "req-1",
		StartTime: timestamppb.New(time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)),
		Payload: &alsv1.AccessEvent_AccessLog{
			AccessLog: &alsv1.HTTPAccessLog{
				Method:     "GET",
				Path:       "/v1/models",
				StatusCode: 200,
			},
		},
	}

	var buf bytes.Buffer
	sink := stdout.New(&buf)
	if err := sink.WriteBatch(t.Context(), "batch-1", []*alsv1.AccessEvent{event}); err != nil {
		t.Fatalf("stdout.Sink.WriteBatch() error = %v", err)
	}

	out := buf.String()
	if !strings.Contains(out, `"request_id":"req-1"`) && !strings.Contains(out, `"request_id": "req-1"`) {
		t.Errorf("stdout.Sink output = %q, want request_id=req-1", out)
	}
}
