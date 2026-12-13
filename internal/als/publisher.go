package als

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/twmb/franz-go/pkg/kgo"

	"github.com/lgc202/ingate/internal/pkg/accesslog"
)

const (
	maxInFlight            = 4 * accesslog.MaxBatchSize
	maxSpillBatchesPerTurn = 8
	retryInterval          = 200 * time.Millisecond
	maxRetryDelay          = 5 * time.Second
)

// publisher 负责把 memoryBuffer 中的访问日志流式发往 Kafka，
// 故障或饱和时落盘到 spool，并在 Kafka 恢复后与实时流量并行回放磁盘积压。
type publisher struct {
	kafka  *kgo.Client
	buffer *memoryBuffer
	spool  *spool
	logger *slog.Logger
}

type deliveryResult struct {
	record *kgo.Record
	err    error
	replay bool
}

// publishState 仅由 publisher.run 单协程独占访问。
type publishState struct {
	liveInFlight   int
	replayInFlight int
	diskBacklog    bool
	pendingAck     bool

	spillPending []*kgo.Record
	replayRetry  []*kgo.Record

	retryAt time.Time
	delay   time.Duration
}

func newPublisher(kafka *kgo.Client, buffer *memoryBuffer, spool *spool, logger *slog.Logger) *publisher {
	return &publisher{
		kafka:  kafka,
		buffer: buffer,
		spool:  spool,
		logger: logger,
	}
}

// run 单协程调度实时直发、磁盘落盘与积压回放。结果通道容量覆盖整个在途窗口，
// 确保 Kafka 投递回调绝不阻塞。
func (p *publisher) run(ctx context.Context) error {
	retryTimer := time.NewTimer(0)
	retryTimer.Stop()
	defer retryTimer.Stop()

	results := make(chan deliveryResult, maxInFlight)
	state := publishState{diskBacklog: p.spool.hasBacklog()}
	var armedRetryAt time.Time

	for ctx.Err() == nil {
		p.advance(ctx, &state, results)

		var retryCh <-chan time.Time
		if !state.retryAt.IsZero() {
			if !state.retryAt.Equal(armedRetryAt) {
				retryTimer.Reset(max(time.Until(state.retryAt), 0))
				armedRetryAt = state.retryAt
			}

			retryCh = retryTimer.C
		} else if !armedRetryAt.IsZero() {
			retryTimer.Stop()
			armedRetryAt = time.Time{}
		}

		// 若存在未落盘记录且磁盘已满，暂不监听 buffer.notify 避免空转，等重试定时器或投递结果唤醒。
		var notifyCh <-chan struct{}
		if len(state.spillPending) == 0 {
			notifyCh = p.buffer.notify
		}

		select {
		case <-ctx.Done():
		case <-retryCh:
			state.retryAt = time.Time{}
			armedRetryAt = time.Time{}
		case <-notifyCh:
		case res := <-results:
			p.complete(ctx, &state, res)
			for len(results) > 0 {
				p.complete(ctx, &state, <-results)
			}
		}
	}

	return p.drain(ctx, &state, results)
}

func (p *publisher) advance(ctx context.Context, state *publishState, results chan<- deliveryResult) {
	backingOff := state.backingOff(time.Now())

	// 1. 完成上次磁盘回放的确认。
	if state.pendingAck && !backingOff {
		if err := p.spool.ack(ctx); err != nil {
			p.retry(ctx, state, fmt.Errorf("ack access log queue: %w", err))
			return
		}

		state.pendingAck = false
		state.diskBacklog = p.spool.hasBacklog()
	}

	// 2. 退避期间或 Kafka 在途窗口已满时，把待发数据转存磁盘以释放内存接收缓冲。
	if backingOff || (state.inFlight() >= maxInFlight && (len(state.spillPending) > 0 || p.buffer.hasRecords())) {
		p.spill(ctx, state)
	}

	if backingOff {
		return
	}

	// 3. 磁盘存在积压时预留一批回放窗口，与实时流量并行消化积压。
	if state.diskBacklog && state.replayInFlight == 0 && state.inFlight() <= maxInFlight-accesslog.MaxBatchSize {
		p.replayNext(ctx, state, results)
	}

	// 4. 健康状态下优先消化上次残留记录，再把内存缓冲直接流式发往 Kafka。
	for !state.backingOff(time.Now()) && state.inFlight() < maxInFlight {
		limit := min(maxInFlight-state.inFlight(), accesslog.MaxBatchSize)
		batch := takePending(state, p.buffer, limit)
		if len(batch) == 0 {
			break
		}

		p.submit(ctx, state, batch, false, results)
	}
}

func (p *publisher) spill(ctx context.Context, state *publishState) {
	for range maxSpillBatchesPerTurn {
		if ctx.Err() != nil {
			return
		}

		if len(state.spillPending) == 0 {
			state.spillPending = p.buffer.take(accesslog.MaxBatchSize)
			if len(state.spillPending) == 0 {
				return
			}
		}

		saved, err := p.spool.save(state.spillPending)
		if saved > 0 {
			state.diskBacklog = true
			state.spillPending = state.spillPending[saved:]
			if len(state.spillPending) == 0 {
				state.spillPending = nil
			}
		}

		if err != nil {
			if !errors.Is(err, errSpoolFull) {
				p.logger.WarnContext(ctx, "buffer access logs to disk", "error", err)
			}

			return
		}
	}
}

func (p *publisher) replayNext(ctx context.Context, state *publishState, results chan<- deliveryResult) {
	if len(state.replayRetry) > 0 {
		batch := state.replayRetry
		state.replayRetry = nil
		p.submit(ctx, state, batch, true, results)

		return
	}

	for state.diskBacklog && ctx.Err() == nil {
		records, err := p.spool.peek(ctx)
		if err == nil {
			p.submit(ctx, state, records, true, results)
			return
		}

		if errors.Is(err, errCorruptSpoolBatch) {
			p.logger.ErrorContext(ctx, "skip corrupt access log queue batch", "error", err)
			if ackErr := p.spool.ack(ctx); ackErr != nil {
				p.retry(ctx, state, fmt.Errorf("skip corrupt access log queue batch: %w", ackErr))
				return
			}

			state.diskBacklog = p.spool.hasBacklog()
			continue
		}

		state.diskBacklog = p.spool.hasBacklog()
		p.retry(ctx, state, fmt.Errorf("read access log queue: %w", err))

		return
	}
}

func (p *publisher) submit(
	ctx context.Context,
	state *publishState,
	records []*kgo.Record,
	replay bool,
	results chan<- deliveryResult,
) {
	if replay {
		state.replayInFlight += len(records)
	} else {
		state.liveInFlight += len(records)
	}

	for _, record := range records {
		p.kafka.TryProduce(ctx, record, func(_ *kgo.Record, err error) {
			results <- deliveryResult{record: record, err: err, replay: replay}
		})
	}
}

func (p *publisher) complete(ctx context.Context, state *publishState, res deliveryResult) {
	if state.applyResult(res) {
		p.retry(ctx, state, res.err)
	}
}

func (p *publisher) retry(ctx context.Context, state *publishState, err error) {
	if delay, armed := state.scheduleRetry(time.Now()); armed {
		p.logger.WarnContext(ctx, "retry access log delivery", "delay", delay, "error", err)
	}
}

// drain 封口内存缓冲，等待在途投递返回，并把未确认的实时记录和内存残留写入磁盘队列。
// 回放失败的批次仍保留在磁盘队列中，无需重写。
func (p *publisher) drain(ctx context.Context, state *publishState, results <-chan deliveryResult) error {
	remaining := p.buffer.closeAndDrain()

	for state.inFlight() > 0 {
		p.complete(ctx, state, <-results)
	}

	var ackErr error
	if state.pendingAck {
		ackErr = p.spool.ack(context.WithoutCancel(ctx))
	}

	unsaved := make([]*kgo.Record, 0, len(state.spillPending)+len(remaining))
	unsaved = append(unsaved, state.spillPending...)
	unsaved = append(unsaved, remaining...)
	if len(unsaved) == 0 {
		return ackErr
	}

	saved, err := p.spool.save(unsaved)
	if err != nil {
		return errors.Join(ackErr, fmt.Errorf("save access logs at shutdown (%d unsaved): %w", len(unsaved)-saved, err))
	}

	return ackErr
}

func (s *publishState) inFlight() int {
	return s.liveInFlight + s.replayInFlight
}

func (s *publishState) backingOff(now time.Time) bool {
	return !s.retryAt.IsZero() && now.Before(s.retryAt)
}

func (s *publishState) scheduleRetry(now time.Time) (time.Duration, bool) {
	if s.backingOff(now) {
		return 0, false
	}

	s.delay = min(max(s.delay*2, retryInterval), maxRetryDelay)
	s.retryAt = now.Add(s.delay)

	return s.delay, true
}

func (s *publishState) applyResult(res deliveryResult) (failed bool) {
	if res.replay {
		s.replayInFlight--
	} else {
		s.liveInFlight--
	}

	if res.err != nil {
		if res.replay {
			s.replayRetry = append(s.replayRetry, res.record)
		} else {
			s.spillPending = append(s.spillPending, res.record)
		}

		return true
	}

	if res.replay && s.replayInFlight == 0 && len(s.replayRetry) == 0 {
		s.pendingAck = true
	}

	if s.retryAt.IsZero() && len(s.spillPending) == 0 && len(s.replayRetry) == 0 {
		s.delay = 0
	}

	return false
}

func takePending(state *publishState, buffer *memoryBuffer, limit int) []*kgo.Record {
	if len(state.spillPending) == 0 {
		return buffer.take(limit)
	}

	take := min(len(state.spillPending), limit)
	batch := state.spillPending[:take]
	state.spillPending = state.spillPending[take:]
	if len(state.spillPending) == 0 {
		state.spillPending = nil
	}

	return batch
}
