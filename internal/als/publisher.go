package als

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/twmb/franz-go/pkg/kgo"

	"github.com/lgc202/ingate/internal/pkg/accesslog"
)

const (
	memoryBatches = 16 // 每批最多 MaxBatchSize 条，队列满时按上报协议拒收。
	maxInFlight   = 4 * accesslog.MaxBatchSize
	retryInterval = 200 * time.Millisecond
	maxRetryDelay = 5 * time.Second
)

type publisher struct {
	produce func(context.Context, *kgo.Record, func(*kgo.Record, error))
	spool   *spool
	logger  *slog.Logger
	queue   chan []*kgo.Record

	mu      sync.Mutex
	stopped bool
}

type deliveryResult struct {
	record *kgo.Record
	err    error
}

// deliveryState 仅由 publisher.run 协程独占读写，协调直发 Kafka 与磁盘队列回放两种模式：
// - 无磁盘积压且未在退避中：内存批次直接异步发往 Kafka（最多 maxInFlight 条在途）；
// - 发生投递失败、在途满或已有磁盘积压：新批次落入 spool 磁盘队列，等在途归零后逐批 peek -> 重发 -> ack。
type deliveryState struct {
	inFlight    int
	replaying   bool
	diskBacklog bool
	ackReplay   bool
	pending     []*kgo.Record
	replay      []*kgo.Record
	retryAt     time.Time
	delay       time.Duration
}

func newPublisher(
	produce func(context.Context, *kgo.Record, func(*kgo.Record, error)),
	spool *spool,
	logger *slog.Logger,
) *publisher {
	return &publisher{
		produce: produce,
		spool:   spool,
		logger:  logger,
		queue:   make(chan []*kgo.Record, memoryBatches),
	}
}

func (p *publisher) enqueue(records []*kgo.Record) bool {
	p.mu.Lock()
	defer p.mu.Unlock()

	if p.stopped {
		return false
	}

	select {
	case p.queue <- records:
		return true
	default:
		return false
	}
}

// run 单独管理投递预算和磁盘队列。结果通道有一个在途窗口的容量，Kafka
// 回调可立即返回，即使发送协程正在同步磁盘。
func (p *publisher) run(ctx context.Context) error {
	ticker := time.NewTicker(retryInterval)
	defer ticker.Stop()

	results := make(chan deliveryResult, maxInFlight)
	state := deliveryState{diskBacklog: p.spool.hasBacklog()}
	for ctx.Err() == nil {
		p.advance(ctx, &state, results)

		var next <-chan []*kgo.Record
		if len(state.pending) == 0 {
			next = p.queue
		}

		select {
		case <-ctx.Done():
		case <-ticker.C:
		case state.pending = <-next:
		case result := <-results:
			p.complete(ctx, &state, result)
			// 汇总已经返回的失败记录，再做一次磁盘容量检查。
			for len(results) != 0 {
				p.complete(ctx, &state, <-results)
			}
		}
	}

	return p.drain(ctx, &state, results)
}

func (p *publisher) advance(ctx context.Context, state *deliveryState, results chan<- deliveryResult) {
	waiting := time.Now().Before(state.retryAt)
	if state.ackReplay && !waiting {
		if err := p.spool.ack(ctx); err != nil {
			p.retry(ctx, state, err)
			return
		}

		state.ackReplay = false
		state.diskBacklog = p.spool.hasBacklog()
		state.delay = 0
	}

	if len(state.pending) != 0 && (waiting || state.diskBacklog || state.inFlight+len(state.pending) > maxInFlight) {
		saved, err := p.spool.save(state.pending)
		if err != nil && !errors.Is(err, errSpoolFull) {
			p.logger.WarnContext(ctx, "buffer access logs", "error", err)
		}

		state.pending = state.pending[saved:]
		if len(state.pending) == 0 {
			state.pending = nil
		}

		state.diskBacklog = state.diskBacklog || saved != 0
	}

	if waiting || state.replaying {
		return
	}

	if state.diskBacklog {
		if state.inFlight == 0 {
			p.startReplay(ctx, state, results)
		}

		return
	}

	if len(state.pending) != 0 && state.inFlight+len(state.pending) <= maxInFlight {
		p.submit(ctx, state, state.pending, results)
		state.pending = nil
	}
}

func (p *publisher) startReplay(ctx context.Context, state *deliveryState, results chan<- deliveryResult) {
	if len(state.replay) == 0 {
		records, err := p.spool.peek(ctx)
		if err != nil {
			state.diskBacklog = p.spool.hasBacklog()
			p.retry(ctx, state, fmt.Errorf("read access log queue: %w", err))

			return
		}

		state.replay = records
	}

	p.submit(ctx, state, state.replay, results)
	state.replay = nil
	state.replaying = true
}

func (p *publisher) submit(ctx context.Context, state *deliveryState, records []*kgo.Record, results chan<- deliveryResult) {
	state.inFlight += len(records)
	for _, record := range records {
		p.produce(ctx, record, func(_ *kgo.Record, err error) {
			results <- deliveryResult{record: record, err: err}
		})
	}
}

func (p *publisher) complete(ctx context.Context, state *deliveryState, result deliveryResult) {
	state.inFlight--
	if result.err != nil {
		if state.replaying {
			state.replay = append(state.replay, result.record)
		} else {
			state.pending = append(state.pending, result.record)
		}

		p.retry(ctx, state, result.err)
	}

	if state.inFlight == 0 {
		state.ackReplay = state.replaying && len(state.replay) == 0
		state.replaying = false
		if result.err == nil && len(state.pending) == 0 && len(state.replay) == 0 {
			state.delay = 0
			state.retryAt = time.Time{}
		}
	}
}

func (p *publisher) retry(ctx context.Context, state *deliveryState, err error) {
	if time.Now().Before(state.retryAt) {
		return
	}

	state.delay = min(max(state.delay*2, retryInterval), maxRetryDelay)
	state.retryAt = time.Now().Add(state.delay)
	p.logger.WarnContext(ctx, "retry access log delivery", "delay", state.delay, "error", err)
}

// drain 收集投递结果并写回未确认的内存记录。回放失败的批次仍在磁盘。
func (p *publisher) drain(ctx context.Context, state *deliveryState, results <-chan deliveryResult) error {
	p.mu.Lock()
	p.stopped = true
	p.mu.Unlock()

	for state.inFlight != 0 {
		p.complete(ctx, state, <-results)
	}

	var ackErr error
	if state.ackReplay {
		ackErr = p.spool.ack(context.WithoutCancel(ctx))
	}

	pending := state.pending
	for len(pending) != 0 || len(p.queue) != 0 {
		if len(pending) == 0 {
			pending = <-p.queue
		}

		saved, err := p.spool.save(pending)
		if err != nil {
			return errors.Join(ackErr, fmt.Errorf("save access logs at shutdown (%d held, %d batches queued): %w",
				len(pending)-saved, len(p.queue), err))
		}

		pending = nil
	}

	return ackErr
}
