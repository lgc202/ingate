package accesslog

import (
	"context"
	"errors"
	"testing"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	alsv1 "github.com/lgc202/ingate/internal/pkg/rpc/gen/als/v1"
)

type stubSink struct {
	batches []string
	err     error
}

func (s *stubSink) WriteBatch(_ context.Context, batchID string, _ []*alsv1.AccessEvent) error {
	s.batches = append(s.batches, batchID)

	return s.err
}

func TestNoopAndMultiSink(t *testing.T) {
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

	if err := (NoopSink{}).WriteBatch(t.Context(), "batch-1", []*alsv1.AccessEvent{event}); err != nil {
		t.Errorf("NoopSink.WriteBatch() error = %v, want nil", err)
	}

	boom := errors.New("secondary failed")
	s1 := &stubSink{}
	s2 := &stubSink{err: boom}
	multi := NewMultiSink(nil, s1, s2)

	err := multi.WriteBatch(t.Context(), "batch-42", []*alsv1.AccessEvent{event})
	if !errors.Is(err, boom) {
		t.Errorf("MultiSink.WriteBatch() error = %v, want %v", err, boom)
	}

	if len(s1.batches) != 1 || s1.batches[0] != "batch-42" || len(s2.batches) != 1 || s2.batches[0] != "batch-42" {
		t.Errorf("MultiSink batches = (%v, %v), want both [batch-42]", s1.batches, s2.batches)
	}
}
