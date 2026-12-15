package sinkworker

import (
	"errors"
	"fmt"
	"time"

	"github.com/twmb/franz-go/pkg/kgo"
	"google.golang.org/protobuf/proto"

	"github.com/lgc202/ingate/internal/pkg/accesslog"
	alsv1 "github.com/lgc202/ingate/internal/pkg/rpc/gen/als/v1"
)

const (
	maxClockSkew = 5 * time.Minute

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

type decodedEvent struct {
	event *alsv1.AccessEvent
	// id 是事件在单分区内的逻辑唯一标识（<namespace>/<request_id>/<event_type>）。
	id string
}

// decodePartition 解码并校验单个分区批次中的记录：
// 合法记录按事件逻辑标识在批内去重，非法记录转为只保留源坐标的死信消息。
func decodePartition(records []*kgo.Record, now time.Time) ([]decodedEvent, []*kgo.Record, error) {
	events := make([]decodedEvent, 0, len(records))
	var rejected []*kgo.Record
	seen := make(map[string]struct{}, len(records))
	cutoff := now.UTC().Truncate(24*time.Hour).AddDate(0, 0, 1-accesslog.DetailRetentionDays)
	latest := now.Add(maxClockSkew)
	for _, record := range records {
		event, err := decodeRecord(record, cutoff, latest)
		if err != nil {
			deadLetter, err := newDeadLetterRecord(record, err)
			if err != nil {
				return nil, nil, err
			}

			rejected = append(rejected, deadLetter)
			continue
		}

		id := string(record.Key) + "/" + accesslog.EventType(event)
		if _, exists := seen[id]; exists {
			continue
		}

		seen[id] = struct{}{}
		events = append(events, decodedEvent{event: event, id: id})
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

// newDeadLetterRecord 只保留源主题、分区、位点和拒绝原因，避免把无效原始载荷再次落入死信主题。
func newDeadLetterRecord(record *kgo.Record, reason error) (*kgo.Record, error) {
	rejection := &alsv1.RejectedAccessEvent{
		Topic:     record.Topic,
		Partition: record.Partition,
		Offset:    record.Offset,
		Reason:    reason.Error(),
	}
	data, err := proto.Marshal(rejection)
	if err != nil {
		return nil, fmt.Errorf("encode rejected access log: %w", err)
	}

	return &kgo.Record{Topic: accesslog.DeadLetterTopic, Value: data}, nil
}
