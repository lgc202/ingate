package sinkworker

import (
	"context"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/twmb/franz-go/pkg/kgo"

	alsv1 "github.com/lgc202/ingate/api/als/v1"
	"github.com/lgc202/ingate/internal/pkg/accesslog"
	accesslogstore "github.com/lgc202/ingate/internal/pkg/accesslog/store"
)

const (
	flushBatchSize = 4 * accesslog.MaxBatchSize
	flushInterval  = 250 * time.Millisecond
	pauseHighWater = 4 * flushBatchSize
	pauseLowWater  = flushBatchSize
	batchTimeout   = 25 * time.Second
	revokeTimeout  = 5 * time.Second
)

// partitionQueue 管理单个分区的待处理记录缓冲与高/低水位背压状态。
type partitionQueue struct {
	mu       sync.Mutex
	records  []*kgo.Record
	paused   bool
	draining bool
	notify   chan struct{}
}

type dequeueResult struct {
	records      []*kgo.Record
	shouldResume bool
	hasPending   bool
	done         bool
}

// partitionWorker 在独立协程内按位点顺序消费单个分区，支持双触发攒批与限时优雅排空。
type partitionWorker struct {
	topic     string
	partition int32
	worker    *worker
	session   *consumerSession
	kafka     *kgo.Client
	queue     *partitionQueue
	cancel    context.CancelFunc
	done      chan struct{}
}

// partitionBatch 跟踪单个分区批次在失败重试间的推进状态，避免重复写 ClickHouse 或重复投递死信。
type partitionBatch struct {
	partition int32
	first     int64
	last      *kgo.Record

	events   []decodedEvent
	written  bool
	toMark   []decodedEvent
	rejected []*kgo.Record
}

func newPartitionQueue() *partitionQueue {
	return &partitionQueue{notify: make(chan struct{}, 1)}
}

func (q *partitionQueue) enqueue(records []*kgo.Record, highWater int) bool {
	if len(records) == 0 {
		return false
	}

	q.mu.Lock()
	if q.draining {
		q.mu.Unlock()
		return false
	}

	q.records = append(q.records, records...)
	shouldPause := !q.paused && len(q.records) >= highWater
	if shouldPause {
		q.paused = true
	}

	q.mu.Unlock()
	q.signal()

	return shouldPause
}

func (q *partitionQueue) dequeue(batchSize, lowWater int, force bool) dequeueResult {
	q.mu.Lock()
	defer q.mu.Unlock()

	n := len(q.records)
	if n == 0 {
		return dequeueResult{done: q.draining}
	}

	if !force && !q.draining && n < batchSize {
		return dequeueResult{hasPending: true}
	}

	take := min(n, batchSize)
	var batch []*kgo.Record
	if take == n {
		batch = q.records
		q.records = nil
	} else {
		batch = slices.Clone(q.records[:take])
		remaining := copy(q.records, q.records[take:])
		clear(q.records[remaining:])
		q.records = q.records[:remaining]
	}

	shouldResume := false
	if q.paused && len(q.records) <= lowWater {
		q.paused = false
		shouldResume = true
	}

	return dequeueResult{
		records:      batch,
		shouldResume: shouldResume,
		hasPending:   len(q.records) > 0,
	}
}

func (q *partitionQueue) startDrain() {
	q.mu.Lock()
	q.draining = true
	q.mu.Unlock()

	q.signal()
}

func (q *partitionQueue) isDraining() bool {
	q.mu.Lock()
	defer q.mu.Unlock()

	return q.draining
}

func (q *partitionQueue) signal() {
	select {
	case q.notify <- struct{}{}:
	default:
	}
}

func (p *partitionWorker) run(ctx context.Context) {
	defer close(p.done)

	timer := time.NewTimer(flushInterval)
	timer.Stop()
	timerActive := false
	defer timer.Stop()

	for ctx.Err() == nil {
		res := p.queue.dequeue(flushBatchSize, pauseLowWater, false)
		if res.shouldResume {
			p.resumeFetch()
		}

		if len(res.records) > 0 {
			if timerActive {
				timer.Stop()
				timerActive = false
			}

			if !p.flush(ctx, res.records) {
				return
			}

			continue
		}

		if res.done {
			return
		}

		if res.hasPending && !timerActive {
			timer.Reset(flushInterval)
			timerActive = true
		}

		select {
		case <-ctx.Done():
			return
		case <-p.queue.notify:
		case <-timer.C:
			timerActive = false
			timed := p.queue.dequeue(flushBatchSize, pauseLowWater, true)
			if timed.shouldResume {
				p.resumeFetch()
			}

			if len(timed.records) > 0 && !p.flush(ctx, timed.records) {
				return
			}
		}
	}
}

func (p *partitionWorker) revoke(ctx context.Context) {
	p.queue.startDrain()

	timer := time.NewTimer(revokeTimeout)
	defer timer.Stop()

	select {
	case <-p.done:
		return
	case <-ctx.Done():
	case <-timer.C:
	}

	p.cancel()
	<-p.done
}

func (p *partitionWorker) abort() {
	p.cancel()
	<-p.done
}

func (p *partitionWorker) resumeFetch() {
	p.kafka.ResumeFetchPartitions(map[string][]int32{p.topic: {p.partition}})
}

func (p *partitionWorker) flush(ctx context.Context, records []*kgo.Record) bool {
	first, last := records[0], records[len(records)-1]
	events, rejected, err := decodePartition(records, time.Now())
	if err != nil {
		p.session.fail(fmt.Errorf("decode access log partition %d at offsets %d–%d: %w",
			first.Partition, first.Offset, last.Offset, err))

		return false
	}

	batch := partitionBatch{
		partition: first.Partition,
		first:     first.Offset,
		last:      last,
		events:    events,
		rejected:  rejected,
	}
	for delay := initialRetry; ctx.Err() == nil; delay = min(delay*2, maxRetry) {
		err := p.flushAttempt(ctx, &batch)
		if err == nil {
			return true
		}

		if ctx.Err() != nil {
			return false
		}

		if fatalFetch(err) {
			p.session.fail(err)
			return false
		}

		if groupOwnershipLost(err) {
			if p.queue.isDraining() {
				p.worker.logger.WarnContext(ctx, "skip access log offset commit after partition revoke",
					"topic", p.topic, "partition", p.partition,
					"first_offset", batch.first, "last_offset", last.Offset, "error", err)

				return false
			}

			p.session.fail(err)

			return false
		}

		p.worker.logger.WarnContext(ctx, "retry access log batch",
			"topic", p.topic, "partition", p.partition,
			"first_offset", batch.first, "last_offset", last.Offset, "delay", delay, "error", err)
		if !waitRetry(ctx, delay) {
			return false
		}
	}

	return false
}

func (p *partitionWorker) flushAttempt(ctx context.Context, batch *partitionBatch) error {
	if !p.acquireWrite(ctx) {
		return ctx.Err()
	}

	defer p.releaseWrite()

	attempt, cancel := context.WithTimeout(ctx, batchTimeout)
	defer cancel()

	return p.processBatch(attempt, batch)
}

func (p *partitionWorker) acquireWrite(ctx context.Context) bool {
	select {
	case p.worker.writeSem <- struct{}{}:
		return true
	case <-ctx.Done():
		return false
	}
}

func (p *partitionWorker) releaseWrite() {
	<-p.worker.writeSem
}

// processBatch 按固定顺序提交单个分区的一批记录，保证失败重试可幂等续跑：
// 1. Redis 查重并批量写入 ClickHouse；
// 2. 回写 Redis 去重标记；
// 3. 将本批非法记录发往死信主题；
// 4. 提交该分区末尾位点。
func (p *partitionWorker) processBatch(ctx context.Context, batch *partitionBatch) error {
	if !batch.written {
		fresh, err := p.worker.dedup.unseen(ctx, batch.events)
		if err != nil {
			return err
		}

		if len(fresh) > 0 {
			if err := accesslogstore.WriteEvents(ctx, p.worker.clickhouse, extractEvents(fresh)); err != nil {
				return err
			}
		}

		batch.written = true
		batch.events = nil
		batch.toMark = fresh
	}

	if len(batch.toMark) > 0 {
		if err := p.worker.dedup.markWritten(ctx, batch.toMark); err != nil {
			return err
		}

		batch.toMark = nil
	}

	if len(batch.rejected) > 0 {
		if err := p.publishRejected(ctx, batch); err != nil {
			return err
		}
	}

	if err := p.kafka.CommitRecords(ctx, batch.last); err != nil {
		return fmt.Errorf("commit access log offset: %w", err)
	}

	return nil
}

func (p *partitionWorker) publishRejected(ctx context.Context, batch *partitionBatch) error {
	failed, confirmed, firstErr := collectProduceFailures(p.kafka.ProduceSync(ctx, batch.rejected...))
	batch.rejected = failed
	if confirmed > 0 {
		p.worker.logger.WarnContext(ctx, "rejected access logs", "count", confirmed, "partition", batch.partition)
	}

	if firstErr != nil {
		return fmt.Errorf("publish rejected access logs: %w", firstErr)
	}

	return nil
}

func extractEvents(decoded []decodedEvent) []*alsv1.AccessEvent {
	rows := make([]*alsv1.AccessEvent, len(decoded))
	for i, item := range decoded {
		rows[i] = item.event
	}

	return rows
}
