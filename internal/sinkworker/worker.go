package sinkworker

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/redis/go-redis/v9"
	"github.com/twmb/franz-go/pkg/kerr"
	"github.com/twmb/franz-go/pkg/kgo"
	"google.golang.org/protobuf/proto"

	alsv1 "github.com/lgc202/ingate/api/als/v1"
	"github.com/lgc202/ingate/internal/pkg/accesslog"
)

const (
	batchTimeout = 25 * time.Second
	redisTimeout = 3 * time.Second
	maxClockSkew = 5 * time.Minute
	initialRetry = 200 * time.Millisecond
	maxRetry     = 5 * time.Second

	// ClickHouse 分钟表使用 UInt32 秒级 DateTime。2106 年上界落在年中，
	// 因此只接受到 2105 年末，给统计桶取整和分区保留期留出余量。
	lastAccessLogYear = 2105
)

var (
	errEventTooLarge          = errors.New("event_too_large")
	errInvalidProtobuf        = errors.New("invalid_protobuf")
	errInvalidEvent           = errors.New("invalid_event")
	errInvalidPartitionKey    = errors.New("invalid_partition_key")
	errOutsideDetailRetention = errors.New("outside_detail_retention")
	errFutureStartTime        = errors.New("future_start_time")
)

type worker struct {
	kafka       consumer
	writeEvents func(context.Context, []*alsv1.AccessEvent) error
	redis       redis.UniversalClient
	ttl         time.Duration
	logger      *slog.Logger
}

type consumer interface {
	PollRecords(context.Context, int) kgo.Fetches
	AllowRebalance()
	ProduceSync(context.Context, ...*kgo.Record) kgo.ProduceResults
	CommitRecords(context.Context, ...*kgo.Record) error
}

type pendingEvent struct {
	event *alsv1.AccessEvent
	key   string
}

type partitionBatch struct {
	first, last *kgo.Record
	events      []pendingEvent
	rejected    []*kgo.Record
	toMark      []pendingEvent
	written     bool
}

func (w *worker) run(ctx context.Context) error {
	delay := initialRetry
	for ctx.Err() == nil {
		processed, err := w.poll(ctx)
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

func (w *worker) poll(ctx context.Context) (bool, error) {
	fetches := w.kafka.PollRecords(ctx, accesslog.MaxBatchSize)
	defer w.kafka.AllowRebalance()

	// 同一次拉取可能同时返回成功分区与错误分区。先保留并处理返回的记录，
	// 因为 franz-go 已经推进这些分区的拉取游标。
	type partitionKey struct {
		topic string
		id    int32
	}

	partitions := make(map[partitionKey][]*kgo.Record)
	fetches.EachPartition(func(partition kgo.FetchTopicPartition) {
		if len(partition.Records) != 0 {
			key := partitionKey{topic: partition.Topic, id: partition.Partition}
			partitions[key] = append(partitions[key], partition.Records...)
		}
	})

	batchCtx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)

	var group sync.WaitGroup
	for _, records := range partitions {
		group.Go(func() {
			if err := w.processPartition(batchCtx, records); err != nil {
				cancel(err)
			}
		})
	}

	group.Wait()
	if err := context.Cause(batchCtx); err != nil {
		if ctx.Err() != nil {
			return false, nil
		}

		return false, err
	}

	failures := fetches.Errors()
	for _, failure := range failures {
		err := fmt.Errorf("poll Kafka topic %q partition %d: %w", failure.Topic, failure.Partition, failure.Err)
		if fatalFetch(failure.Err) {
			return false, err
		}

		w.logger.WarnContext(ctx, "retry access log fetch", "error", err)
	}

	return len(failures) == 0, nil
}

func (w *worker) processPartition(ctx context.Context, records []*kgo.Record) error {
	first, last := records[0], records[len(records)-1]
	events, rejected, err := partitionEvents(records, time.Now())
	if err != nil {
		return fmt.Errorf("decode access log partition %d at offsets %d–%d: %w",
			first.Partition, first.Offset, last.Offset, err)
	}

	batch := partitionBatch{first: first, last: last, events: events, rejected: rejected}
	for delay := initialRetry; ctx.Err() == nil; delay = min(delay*2, maxRetry) {
		attempt, cancel := context.WithTimeout(ctx, batchTimeout)
		err := w.processBatch(attempt, &batch)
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
			"topic", last.Topic, "partition", last.Partition,
			"first_offset", first.Offset, "last_offset", last.Offset, "delay", delay, "error", err)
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
func (w *worker) processBatch(ctx context.Context, batch *partitionBatch) error {
	if !batch.written {
		if err := w.writeBatch(ctx, batch); err != nil {
			return err
		}
	}

	if err := w.markWritten(ctx, batch.toMark); err != nil {
		return err
	}

	batch.toMark = nil
	if len(batch.rejected) != 0 {
		if err := w.publishRejected(ctx, batch); err != nil {
			return err
		}
	}

	if err := w.kafka.CommitRecords(ctx, batch.last); err != nil {
		return fmt.Errorf("commit access log offset: %w", err)
	}

	return nil
}

func (w *worker) writeBatch(ctx context.Context, batch *partitionBatch) error {
	fresh, err := w.unseen(ctx, batch.events)
	if err != nil {
		return err
	}

	rows := make([]*alsv1.AccessEvent, len(fresh))
	for i, event := range fresh {
		rows[i] = event.event
	}

	if len(rows) != 0 {
		if err := w.writeEvents(ctx, rows); err != nil {
			return err
		}
	}

	batch.written = true
	batch.toMark = fresh

	return nil
}

func (w *worker) publishRejected(ctx context.Context, batch *partitionBatch) error {
	results := w.kafka.ProduceSync(ctx, batch.rejected...)
	var firstErr error
	pending := batch.rejected[:0]
	for _, result := range results {
		if result.Err != nil {
			pending = append(pending, result.Record)
			if firstErr == nil {
				firstErr = result.Err
			}
		}
	}

	confirmed := len(batch.rejected) - len(pending)
	clear(batch.rejected[len(pending):])
	batch.rejected = pending
	if confirmed != 0 {
		w.logger.WarnContext(ctx, "rejected access logs", "count", confirmed, "partition", batch.first.Partition)
	}

	if firstErr != nil {
		return fmt.Errorf("publish rejected access logs: %w", firstErr)
	}

	return nil
}

func (w *worker) unseen(ctx context.Context, events []pendingEvent) ([]pendingEvent, error) {
	if len(events) == 0 {
		return nil, nil
	}

	lookup, cancel := context.WithTimeout(ctx, redisTimeout)
	defer cancel()

	pipe := w.redis.Pipeline()
	checks := make([]*redis.StringCmd, len(events))
	for i, event := range events {
		checks[i] = pipe.GetEx(lookup, event.key, w.ttl)
	}

	_, err := pipe.Exec(lookup)
	if err != nil && !errors.Is(err, redis.Nil) {
		return nil, fmt.Errorf("read access log deduplication markers: %w", err)
	}

	var fresh []pendingEvent
	for i, check := range checks {
		switch err := check.Err(); {
		case errors.Is(err, redis.Nil):
			fresh = append(fresh, events[i])
		case err != nil:
			return nil, fmt.Errorf("read access log deduplication marker: %w", err)
		}
	}

	return fresh, nil
}

func (w *worker) markWritten(ctx context.Context, events []pendingEvent) error {
	if len(events) == 0 {
		return nil
	}

	write, cancel := context.WithTimeout(ctx, redisTimeout)
	defer cancel()

	pipe := w.redis.Pipeline()
	for _, event := range events {
		pipe.Set(write, event.key, "1", w.ttl)
	}

	if _, err := pipe.Exec(write); err != nil {
		return fmt.Errorf("write access log deduplication markers: %w", err)
	}

	return nil
}

func partitionEvents(records []*kgo.Record, now time.Time) ([]pendingEvent, []*kgo.Record, error) {
	events := make([]pendingEvent, 0, len(records))
	var rejected []*kgo.Record
	seen := make(map[string]struct{}, len(records))
	cutoff := now.UTC().Truncate(24*time.Hour).AddDate(0, 0, 1-accesslog.DetailRetentionDays)
	latest := now.Add(maxClockSkew)
	for _, record := range records {
		event, err := decodeRecord(record, cutoff, latest)
		if err != nil {
			// 死信保留源坐标，避免又存储一份无效载荷。
			rejection := &alsv1.RejectedAccessEvent{
				Topic: record.Topic, Partition: record.Partition, Offset: record.Offset, Reason: err.Error(),
			}
			data, err := proto.Marshal(rejection)
			if err != nil {
				return nil, nil, fmt.Errorf("encode rejected access log: %w", err)
			}

			rejected = append(rejected, &kgo.Record{Topic: accesslog.DeadLetterTopic, Value: data})

			continue
		}

		key := "ingate:access-log:v1:" + string(record.Key) + "/" + accesslog.EventType(event)
		if _, exists := seen[key]; exists {
			continue
		}

		seen[key] = struct{}{}
		events = append(events, pendingEvent{event: event, key: key})
	}

	return events, rejected, nil
}

func decodeRecord(record *kgo.Record, cutoff, latest time.Time) (*alsv1.AccessEvent, error) {
	if len(record.Value) > accesslog.MaxEventBytes {
		return nil, errEventTooLarge
	}

	event := new(alsv1.AccessEvent)
	if err := proto.Unmarshal(record.Value, event); err != nil {
		return nil, errInvalidProtobuf
	}

	if err := accesslog.ValidateEvent(event); err != nil {
		return nil, errInvalidEvent
	}

	if accesslog.PartitionKey(event.GetNamespace(), event.GetRequestId()) != string(record.Key) {
		return nil, errInvalidPartitionKey
	}

	start := event.GetStartTime().AsTime()
	if start.Before(cutoff) || start.Year() > lastAccessLogYear {
		return nil, errOutsideDetailRetention
	}

	if start.After(latest) {
		return nil, errFutureStartTime
	}

	return event, nil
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
