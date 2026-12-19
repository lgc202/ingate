package als

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	alsv1 "github.com/lgc202/ingate/internal/pkg/rpc/gen/als/v1"
)

type recordingSink struct {
	mu       sync.Mutex
	failNext bool
	batchIDs []string
	counts   []int
}

func (s *recordingSink) WriteBatch(_ context.Context, batchID string, events []*alsv1.AccessEvent) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.failNext {
		s.failNext = false
		return errors.New("temporary sink failure")
	}

	s.batchIDs = append(s.batchIDs, batchID)
	s.counts = append(s.counts, len(events))

	return nil
}

func TestReceiverWALReplayPreservesDeterministicBatchID(t *testing.T) {
	t.Parallel()

	sink := &recordingSink{failNext: true}
	rec, err := NewReceiver(Options{
		Sink:          sink,
		BatchSize:     2,
		FlushInterval: 30 * time.Millisecond,
		WALDir:        t.TempDir(),
	})
	if err != nil {
		t.Fatalf("NewReceiver() error = %v", err)
	}

	ctx := context.Background()
	_, err = rec.ReportModelLogs(ctx, &alsv1.ReportModelLogsRequest{
		Logs: []*alsv1.ModelLog{
			{Namespace: "default", RequestId: "req-1", StartTime: timestamppb.Now(), RequestedModel: "gpt-4o"},
			{Namespace: "default", RequestId: "req-2", StartTime: timestamppb.Now(), RequestedModel: "gpt-4o"},
		},
	})
	if err != nil {
		t.Fatalf("ReportModelLogs() error = %v", err)
	}

	// 首次刷盘失败应落 WAL；退出末批 Flush 时重放成功并保持同一确定性 batchID。
	runCtx, cancel := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() {
		done <- rec.Run(runCtx)
	}()

	time.Sleep(80 * time.Millisecond)
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("Run() error = %v", err)
	}

	sink.mu.Lock()
	defer sink.mu.Unlock()
	if len(sink.batchIDs) != 1 || sink.counts[0] != 2 || sink.batchIDs[0] == "" {
		t.Fatalf("replayed batches = (%v, %v), want 1 batch of 2 events with non-empty deterministic batchID", sink.batchIDs, sink.counts)
	}
}
