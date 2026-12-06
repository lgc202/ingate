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
	memoryBatches = 16 // 每批最多 MaxBatchSize 条，队列满时按上报协议拒收。
	retryInterval = 200 * time.Millisecond
	retryDelay    = time.Second
)

type publisher struct {
	produce func(context.Context, *kgo.Record, func(*kgo.Record, error))
	spool   *spool
	logger  *slog.Logger
	queue   chan []*kgo.Record
}

type deliveryResult struct {
	entry queuedRecord
	err   error
}

type delivery struct {
	remaining int
	confirmed []uint64
	failed    []*kgo.Record
	err       error
}

func (p *publisher) enqueue(records []*kgo.Record) bool {
	select {
	case p.queue <- records:
		return true
	default:
		return false
	}
}

// run 独占磁盘队列。Kafka 回调只交还确认结果，等待确认期间仍可收取并落盘新批次。
func (p *publisher) run(ctx context.Context) error {
	ticker := time.NewTicker(retryInterval)
	defer ticker.Stop()

	// 一次只有一批在途。完整批次的回调均可返回，即使此时正在提交磁盘事务。
	results := make(chan deliveryResult, accesslog.MaxBatchSize)
	var pending []*kgo.Record
	var flight delivery
	var retryAt time.Time
	for {
		if ctx.Err() != nil {
			return p.drain(pending, flight, results)
		}

		retrying := time.Now().Before(retryAt)
		if len(pending) != 0 && (retrying || p.spool.queued != 0 || len(p.queue) >= memoryBatches/2) {
			batch := pending[:min(len(pending), accesslog.MaxBatchSize)]
			if err := p.spool.save(batch); err != nil {
				p.logger.WarnContext(ctx, "buffer access logs", "count", len(batch), "error", err)
			} else {
				pending = pending[len(batch):]
			}
		}

		if flight.remaining == 0 && !retrying {
			if len(flight.confirmed) != 0 {
				if err := p.spool.remove(flight.confirmed); err != nil {
					p.logger.WarnContext(ctx, "remove delivered access logs", "error", err)
					retryAt = time.Now().Add(retryDelay)

					continue
				}

				flight.confirmed = nil
			}

			entries, err := p.nextDelivery(pending)
			if err != nil {
				p.logger.WarnContext(ctx, "read pending access logs", "error", err)
				retryAt = time.Now().Add(retryDelay)
			} else if len(entries) != 0 {
				flight.remaining = len(entries)
				if entries[0].id == 0 {
					pending = pending[len(entries):]
				}

				for _, entry := range entries {
					p.produce(ctx, entry.record, func(_ *kgo.Record, err error) {
						results <- deliveryResult{entry: entry, err: err}
					})
				}
			}
		}

		// 内存中的待发记录先落盘或进入在途批次，再继续从接收队列取数据。
		var next <-chan []*kgo.Record
		if len(pending) == 0 {
			next = p.queue
		}

		select {
		case <-ctx.Done():
			return p.drain(pending, flight, results)
		case pending = <-next:
		case <-ticker.C:
		case result := <-results:
			flight.add(result)
			if flight.remaining != 0 {
				continue
			}

			pending = append(flight.failed, pending...)
			if flight.err != nil {
				p.logger.WarnContext(ctx, "deliver access logs", "error", flight.err)
				retryAt = time.Now().Add(retryDelay)
			}

			flight = delivery{confirmed: flight.confirmed}
		}
	}
}

func (p *publisher) nextDelivery(pending []*kgo.Record) ([]queuedRecord, error) {
	if p.spool.queued != 0 {
		return p.spool.oldest()
	}

	batch := pending[:min(len(pending), accesslog.MaxBatchSize)]
	entries := make([]queuedRecord, len(batch))
	for i, record := range batch {
		entries[i].record = record
	}

	return entries, nil
}

// drain 由停止接收后的取消触发。已存盘的失败记录继续留在队列中。
func (p *publisher) drain(pending []*kgo.Record, flight delivery, results <-chan deliveryResult) error {
	for flight.remaining > 0 {
		flight.add(<-results)
	}

	var removeErr error
	if len(flight.confirmed) != 0 {
		removeErr = p.spool.remove(flight.confirmed)
	}

	pending = append(flight.failed, pending...)
	for len(pending) != 0 || len(p.queue) != 0 {
		if len(pending) == 0 {
			pending = <-p.queue
		}

		batch := pending[:min(len(pending), accesslog.MaxBatchSize)]
		if err := p.spool.save(batch); err != nil {
			return errors.Join(removeErr, fmt.Errorf("save access logs at shutdown (%d held, %d batches queued): %w",
				len(pending), len(p.queue), err))
		}

		pending = pending[len(batch):]
	}

	return removeErr
}

func (d *delivery) add(result deliveryResult) {
	d.remaining--
	if result.err != nil {
		d.err = result.err
		if result.entry.id == 0 {
			d.failed = append(d.failed, result.entry.record)
		}

		return
	}

	if result.entry.id != 0 {
		d.confirmed = append(d.confirmed, result.entry.id)
	}
}
