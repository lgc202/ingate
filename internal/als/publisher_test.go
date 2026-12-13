package als

import (
	"errors"
	"log/slog"
	"slices"
	"testing"
	"time"

	"github.com/twmb/franz-go/pkg/kgo"

	"github.com/lgc202/ingate/internal/pkg/accesslog"
)

func TestPublishStateBackoffAndRecovery(t *testing.T) {
	var state publishState
	now := time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC)

	delay, armed := state.scheduleRetry(now)
	if !armed || delay != retryInterval || !state.backingOff(now.Add(retryInterval/2)) {
		t.Fatalf("first scheduleRetry = (%s, %v), want (%s, true)", delay, armed, retryInterval)
	}

	// 同一个退避窗口内的后续错误不得重复翻倍。
	if _, armed := state.scheduleRetry(now.Add(time.Millisecond)); armed || state.delay != retryInterval {
		t.Fatalf("duplicate scheduleRetry within window changed delay to %s", state.delay)
	}

	// 退避窗口尚未结束时，其他在途记录成功不得提前清空退避延迟。
	state.liveInFlight = 1
	state.applyResult(deliveryResult{record: &kgo.Record{Value: []byte("ok")}})
	if state.delay != retryInterval {
		t.Fatalf("success during active backoff cleared delay to %s", state.delay)
	}

	// 窗口到期后再次失败才进入下一级指数退避。
	afterFirst := now.Add(retryInterval)
	delay, armed = state.scheduleRetry(afterFirst)
	if !armed || delay != 2*retryInterval {
		t.Fatalf("second scheduleRetry = (%s, %v), want (%s, true)", delay, armed, 2*retryInterval)
	}

	// 退避到期清空 retryAt 且无残留失败时，投递成功应归零退避延迟。
	state.retryAt = time.Time{}
	state.liveInFlight = 1
	state.applyResult(deliveryResult{record: &kgo.Record{Value: []byte("ok")}})
	if state.delay != 0 {
		t.Fatalf("delay after clean success = %s, want 0", state.delay)
	}
}

func TestPublishStateTracksLiveAndReplayIndependently(t *testing.T) {
	first := &kgo.Record{Value: []byte("first")}
	second := &kgo.Record{Value: []byte("second")}
	live := &kgo.Record{Value: []byte("live")}

	state := publishState{liveInFlight: 1, replayInFlight: 2}
	if state.inFlight() != 3 {
		t.Fatalf("inFlight = %d, want 3", state.inFlight())
	}

	// 回放批部分失败时不设置 pendingAck，只保留失败记录供重试。
	state.applyResult(deliveryResult{record: first, replay: true})
	if !state.applyResult(deliveryResult{record: second, err: errors.New("broker down"), replay: true}) {
		t.Fatal("failed replay result should report failure")
	}

	if state.pendingAck || !slices.Equal(state.replayRetry, []*kgo.Record{second}) {
		t.Fatalf("after partial replay failure: pendingAck=%v replayRetry=%v", state.pendingAck, state.replayRetry)
	}

	// 实时记录在途期间，只要重发的回放批全部成功就应立刻标记 pendingAck。
	state.replayRetry = nil
	state.replayInFlight = 1
	state.applyResult(deliveryResult{record: second, replay: true})
	if !state.pendingAck || state.liveInFlight != 1 {
		t.Fatalf("after replay recovery: pendingAck=%v liveInFlight=%d", state.pendingAck, state.liveInFlight)
	}

	// 实时记录失败落入 spillPending，不影响 replay 状态。
	if !state.applyResult(deliveryResult{record: live, err: errors.New("timeout")}) {
		t.Fatal("failed live result should report failure")
	}

	if !slices.Equal(state.spillPending, []*kgo.Record{live}) || state.inFlight() != 0 {
		t.Fatalf("after live failure: spillPending=%v inFlight=%d", state.spillPending, state.inFlight())
	}
}

func TestPublisherSpillAndTakePendingPrioritizeUnsavedRecords(t *testing.T) {
	const limit = 2 * minRotatingSegment
	queue := newTestSpool(t, limit)
	buf := newMemoryBuffer(16, 1<<20)
	p := newPublisher(nil, buf, queue, slog.New(slog.DiscardHandler))

	big := &kgo.Record{Key: make([]byte, maxSpoolKeyBytes-3), Value: make([]byte, accesslog.MaxEventBytes)}
	if !buf.enqueue([]*kgo.Record{big, big, big, big, big}) {
		t.Fatal("enqueue failed")
	}

	var state publishState
	p.spill(t.Context(), &state)
	if !state.diskBacklog {
		t.Fatal("spill did not mark diskBacklog after saving records")
	}

	if len(state.spillPending) == 0 {
		t.Fatal("expected unsaved tail in spillPending when spool reached limit")
	}

	// 恢复直发时应先消费 spillPending，再消费 memoryBuffer。
	extra := &kgo.Record{Key: []byte("k"), Value: []byte("from-buffer")}
	buf.closeAndDrain()
	buf = newMemoryBuffer(16, 1<<20)
	if !buf.enqueue([]*kgo.Record{extra}) {
		t.Fatal("enqueue extra failed")
	}

	unsavedCount := len(state.spillPending)
	first := takePending(&state, buf, unsavedCount)
	if len(first) != unsavedCount || len(state.spillPending) != 0 {
		t.Fatalf("takePending(spillPending) = %d records, remaining %d", len(first), len(state.spillPending))
	}

	second := takePending(&state, buf, 4)
	if !slices.Equal(second, []*kgo.Record{extra}) {
		t.Fatalf("takePending(buffer) = %v, want [from-buffer]", second)
	}
}

func TestPublisherReplayNextSkipsCorruptBatchWithoutLooping(t *testing.T) {
	queue := newTestSpool(t, 1<<20)
	if err := queue.queue.Put([]byte{0xff, 0xff, 0xff, 0xff, 0x00, 0x00, 0x00, 0x00}); err != nil {
		t.Fatal(err)
	}

	buf := newMemoryBuffer(16, 1<<20)
	p := newPublisher(nil, buf, queue, slog.New(slog.DiscardHandler))
	state := publishState{diskBacklog: queue.hasBacklog()}
	results := make(chan deliveryResult, 1)

	p.replayNext(t.Context(), &state, results)
	if state.diskBacklog || !state.retryAt.IsZero() {
		t.Fatalf("after skipping single corrupt batch: diskBacklog=%v retryAt=%v, want false and zero",
			state.diskBacklog, state.retryAt)
	}
}

func TestPublisherDrainPersistsPendingAndBufferedRecords(t *testing.T) {
	queue := newTestSpool(t, 1<<20)
	buf := newMemoryBuffer(16, 1<<20)
	if !buf.enqueue([]*kgo.Record{{Key: []byte("k2"), Value: []byte("buffered")}}) {
		t.Fatal("enqueue failed")
	}

	p := newPublisher(nil, buf, queue, slog.New(slog.DiscardHandler))
	state := publishState{
		spillPending: []*kgo.Record{{Key: []byte("k1"), Value: []byte("pending")}},
	}
	results := make(chan deliveryResult, 1)

	if err := p.drain(t.Context(), &state, results); err != nil {
		t.Fatal(err)
	}

	if buf.enqueue([]*kgo.Record{{Key: []byte("k3"), Value: []byte("late")}}) {
		t.Fatal("buffer still accepted writes after drain")
	}

	got, err := queue.peek(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	if len(got) != 2 || string(got[0].Value) != "pending" || string(got[1].Value) != "buffered" {
		t.Fatalf("drained spool records = %v, want [pending, buffered]", got)
	}
}
