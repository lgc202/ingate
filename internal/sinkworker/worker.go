package sinkworker

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/ClickHouse/clickhouse-go/v2/lib/driver"
	"github.com/redis/go-redis/v9"
	"github.com/twmb/franz-go/pkg/kgo"
	"google.golang.org/protobuf/proto"

	alsv1 "github.com/lgc202/ingate/api/als/v1"
	"github.com/lgc202/ingate/internal/pkg/accesslog"
	"github.com/lgc202/ingate/internal/pkg/accesslog/clickhouse"
)

const (
	batchTimeout = 25 * time.Second
	redisTimeout = 3 * time.Second
	maxClockSkew = 5 * time.Minute
)

type worker struct {
	kafka    *kgo.Client
	database driver.Conn
	redis    redis.UniversalClient
	ttl      time.Duration
	logger   *slog.Logger
}

type pendingEvent struct {
	event *alsv1.AccessEvent
	key   string
}

func (w *worker) run(ctx context.Context) error {
	for ctx.Err() == nil {
		if err := w.poll(ctx); err != nil {
			return err
		}
	}

	return nil
}

func (w *worker) poll(ctx context.Context) error {
	fetches := w.kafka.PollRecords(ctx, accesslog.MaxBatchSize)
	defer w.kafka.AllowRebalance()

	if failures := fetches.Errors(); len(failures) != 0 {
		failure := failures[0]
		if errors.Is(failure.Err, ctx.Err()) {
			return nil
		}

		return fmt.Errorf("poll Kafka topic %q partition %d: %w", failure.Topic, failure.Partition, failure.Err)
	}

	// 停机停止拉取，已取到的记录仍有一个固定预算完成写入和确认。
	batchCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), batchTimeout)
	defer cancel()

	for _, fetch := range fetches {
		for _, topic := range fetch.Topics {
			for _, partition := range topic.Partitions {
				if len(partition.Records) == 0 {
					continue
				}

				if err := w.processBatch(batchCtx, partition.Records); err != nil {
					first, last := partition.Records[0], partition.Records[len(partition.Records)-1]

					return fmt.Errorf("process Kafka topic %q partition %d offsets %d–%d: %w",
						topic.Topic, partition.Partition, first.Offset, last.Offset, err)
				}
			}
		}
	}

	return nil
}

func (w *worker) processBatch(ctx context.Context, records []*kgo.Record) error {
	events, rejected, err := partitionEvents(records, time.Now())
	if err != nil {
		return err
	}

	if len(rejected) != 0 {
		if err := w.kafka.ProduceSync(ctx, rejected...).FirstErr(); err != nil {
			return fmt.Errorf("publish rejected access logs: %w", err)
		}

		w.logger.WarnContext(ctx, "rejected access logs", "count", len(rejected), "partition", records[0].Partition)
	}

	fresh, err := w.unseen(ctx, events)
	if err != nil {
		return err
	}

	rows := make([]*alsv1.AccessEvent, len(fresh))
	for i, event := range fresh {
		rows[i] = event.event
	}

	if err := clickhouse.WriteEvents(ctx, w.database, rows); err != nil {
		return err
	}

	// 即使去重标记写失败，也可以提交已确定落库的连续前缀。
	markErr := w.markWritten(ctx, fresh)
	last := records[len(records)-1]
	if err := w.kafka.CommitRecords(ctx, last); err != nil {
		return errors.Join(markErr, fmt.Errorf("commit access log offset: %w", err))
	}

	if markErr != nil {
		w.logger.WarnContext(ctx, "access logs committed without all deduplication markers",
			"topic", last.Topic, "partition", last.Partition,
			"first_offset", records[0].Offset, "last_offset", last.Offset, "error", markErr)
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
		checks[i] = pipe.Get(lookup, event.key)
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
		event, reason := decodeRecord(record, cutoff, latest)
		if reason != "" {
			// 死信保留源坐标，避免又存储一份无效载荷。
			rejection := &alsv1.RejectedAccessEvent{
				Topic: record.Topic, Partition: record.Partition, Offset: record.Offset, Reason: reason,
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

func decodeRecord(record *kgo.Record, cutoff, latest time.Time) (*alsv1.AccessEvent, string) {
	if len(record.Value) > accesslog.MaxEventBytes {
		return nil, "event_too_large"
	}

	event := new(alsv1.AccessEvent)
	if err := proto.Unmarshal(record.Value, event); err != nil {
		return nil, "invalid_protobuf"
	}

	if err := accesslog.ValidateEvent(event); err != nil {
		return nil, "invalid_event"
	}

	if accesslog.PartitionKey(event.GetNamespace(), event.GetRequestId()) != string(record.Key) {
		return nil, "invalid_partition_key"
	}

	start := event.GetStartTime().AsTime()
	if start.Before(cutoff) || start.Year() > 2105 {
		return nil, "outside_detail_retention"
	}

	if start.After(latest) {
		return nil, "future_start_time"
	}

	return event, ""
}
