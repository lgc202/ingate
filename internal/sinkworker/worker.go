package sinkworker

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/ClickHouse/clickhouse-go/v2/lib/driver"
	"github.com/twmb/franz-go/pkg/kerr"
	"github.com/twmb/franz-go/pkg/kgo"
	"golang.org/x/sync/errgroup"

	alsv1 "github.com/lgc202/ingate/api/als/v1"
	"github.com/lgc202/ingate/internal/pkg/accesslog"
	accesslogstore "github.com/lgc202/ingate/internal/pkg/accesslog/store"
)

const (
	batchTimeout = 25 * time.Second
	initialRetry = 200 * time.Millisecond
	maxRetry     = 5 * time.Second
)

type worker struct {
	dedup      *dedupStore
	clickhouse driver.Conn
	logger     *slog.Logger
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

func (w *worker) run(ctx context.Context, kafka *kgo.Client) error {
	delay := initialRetry
	for ctx.Err() == nil {
		processed, err := w.poll(ctx, kafka)
		if err != nil {
			return err
		}

		if processed {
			delay = initialRetry
			continue
		}

		if !waitRetry(ctx, delay) {
			break
		}

		delay = min(delay*2, maxRetry)
	}

	return nil
}

func (w *worker) poll(ctx context.Context, kafka *kgo.Client) (bool, error) {
	fetches := kafka.PollRecords(ctx, accesslog.MaxBatchSize)
	defer kafka.AllowRebalance()

	// 同一次拉取可能同时返回成功分区与错误分区。先保留并处理返回的记录，
	// 因为 franz-go 已经推进这些分区的拉取游标。
	partitions := groupByPartition(fetches)
	group, batchCtx := errgroup.WithContext(ctx)
	for _, records := range partitions {
		group.Go(func() error {
			return w.processPartition(batchCtx, kafka, records)
		})
	}

	if err := group.Wait(); err != nil {
		if ctx.Err() != nil {
			return false, nil
		}

		return false, err
	}

	failures := fetches.Errors()
	var fatalErr error
	for _, failure := range failures {
		err := fmt.Errorf("poll Kafka topic %q partition %d: %w", failure.Topic, failure.Partition, failure.Err)
		if fatalFetch(failure.Err) {
			if fatalErr == nil {
				fatalErr = err
			}

			continue
		}

		w.logger.WarnContext(ctx, "retry access log fetch", "error", err)
	}

	if fatalErr != nil {
		return false, fatalErr
	}

	return len(partitions) > 0 && len(failures) == 0, nil
}

func (w *worker) processPartition(ctx context.Context, kafka *kgo.Client, records []*kgo.Record) error {
	first, last := records[0], records[len(records)-1]
	events, rejected, err := decodePartition(records, time.Now())
	if err != nil {
		return fmt.Errorf("decode access log partition %d at offsets %d–%d: %w",
			first.Partition, first.Offset, last.Offset, err)
	}

	batch := partitionBatch{
		partition: first.Partition,
		first:     first.Offset,
		last:      last,
		events:    events,
		rejected:  rejected,
	}
	for delay := initialRetry; ctx.Err() == nil; delay = min(delay*2, maxRetry) {
		attempt, cancel := context.WithTimeout(ctx, batchTimeout)
		err := w.processBatch(attempt, kafka, &batch)
		cancel()
		if err == nil {
			return nil
		}

		if groupOwnershipLost(err) || fatalFetch(err) {
			// 组成员失去提交资格后，从已提交位点重新建立消费会话，
			// 避免跨重平衡继续提交此前已拉取的记录。
			return err
		}

		w.logger.WarnContext(ctx, "retry access log batch",
			"topic", last.Topic, "partition", batch.partition,
			"first_offset", batch.first, "last_offset", last.Offset, "delay", delay, "error", err)
		if !waitRetry(ctx, delay) {
			break
		}
	}

	return nil
}

// processBatch 按固定顺序提交单个分区的一批记录，保证失败重试可幂等续跑：
// 1. Redis 查重并批量写入 ClickHouse；
// 2. 回写 Redis 去重标记；
// 3. 将本批非法记录发往死信主题；
// 4. 提交该分区末尾位点。
func (w *worker) processBatch(ctx context.Context, kafka *kgo.Client, batch *partitionBatch) error {
	if !batch.written {
		fresh, err := w.dedup.unseen(ctx, batch.events)
		if err != nil {
			return err
		}

		if len(fresh) > 0 {
			if err := accesslogstore.WriteEvents(ctx, w.clickhouse, extractEvents(fresh)); err != nil {
				return err
			}
		}

		batch.written = true
		batch.events = nil
		batch.toMark = fresh
	}

	if len(batch.toMark) > 0 {
		if err := w.dedup.markWritten(ctx, batch.toMark); err != nil {
			return err
		}

		batch.toMark = nil
	}

	if len(batch.rejected) > 0 {
		if err := w.publishRejected(ctx, kafka, batch); err != nil {
			return err
		}
	}

	if err := kafka.CommitRecords(ctx, batch.last); err != nil {
		return fmt.Errorf("commit access log offset: %w", err)
	}

	return nil
}

func (w *worker) publishRejected(ctx context.Context, kafka *kgo.Client, batch *partitionBatch) error {
	failed, confirmed, firstErr := collectProduceFailures(kafka.ProduceSync(ctx, batch.rejected...))
	batch.rejected = failed
	if confirmed > 0 {
		w.logger.WarnContext(ctx, "rejected access logs", "count", confirmed, "partition", batch.partition)
	}

	if firstErr != nil {
		return fmt.Errorf("publish rejected access logs: %w", firstErr)
	}

	return nil
}

func collectProduceFailures(results kgo.ProduceResults) ([]*kgo.Record, int, error) {
	var failed []*kgo.Record
	var firstErr error
	for _, result := range results {
		if result.Err != nil {
			failed = append(failed, result.Record)
			if firstErr == nil {
				firstErr = result.Err
			}
		}
	}

	return failed, len(results) - len(failed), firstErr
}

func groupByPartition(fetches kgo.Fetches) [][]*kgo.Record {
	type partitionKey struct {
		topic string
		id    int32
	}

	byKey := make(map[partitionKey][]*kgo.Record)
	fetches.EachPartition(func(partition kgo.FetchTopicPartition) {
		if len(partition.Records) == 0 {
			return
		}

		key := partitionKey{topic: partition.Topic, id: partition.Partition}
		byKey[key] = append(byKey[key], partition.Records...)
	})

	partitions := make([][]*kgo.Record, 0, len(byKey))
	for _, records := range byKey {
		partitions = append(partitions, records)
	}

	return partitions
}

func extractEvents(decoded []decodedEvent) []*alsv1.AccessEvent {
	rows := make([]*alsv1.AccessEvent, len(decoded))
	for i, item := range decoded {
		rows[i] = item.event
	}

	return rows
}

func groupOwnershipLost(err error) bool {
	return errors.Is(err, kerr.IllegalGeneration) || errors.Is(err, kerr.UnknownMemberID) ||
		errors.Is(err, kerr.RebalanceInProgress) || errors.Is(err, kerr.StaleMemberEpoch)
}

func fatalFetch(err error) bool {
	_, dataLost := errors.AsType[*kgo.ErrDataLoss](err)

	return dataLost || errors.Is(err, kgo.ErrClientClosed) || errors.Is(err, kerr.OffsetOutOfRange) ||
		errors.Is(err, kerr.FencedInstanceID) ||
		errors.Is(err, kerr.TopicAuthorizationFailed) || errors.Is(err, kerr.GroupAuthorizationFailed) ||
		errors.Is(err, kerr.ClusterAuthorizationFailed) || errors.Is(err, kerr.SaslAuthenticationFailed)
}

func waitRetry(ctx context.Context, delay time.Duration) bool {
	timer := time.NewTimer(delay)
	defer timer.Stop()

	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}
