// Package kafka 提供基于 franz-go 的可选 Kafka 访问日志 Sink，供大规模集群削峰与多消费分析使用。
package kafka

import (
	"context"
	"fmt"

	"github.com/twmb/franz-go/pkg/kgo"
	"google.golang.org/protobuf/proto"

	"github.com/lgc202/ingate/internal/pkg/accesslog"
	alsv1 "github.com/lgc202/ingate/internal/pkg/rpc/gen/als/v1"
)

var _ accesslog.Sink = (*Sink)(nil)

// Sink 将访问日志按 <namespace>/<request_id> 分区键同步投递到 Kafka Topic。
type Sink struct {
	client *kgo.Client
	topic  string
}

// New 构造 Kafka 访问日志写入 Sink；topic 为空时默认使用 accesslog.Topic。
func New(client *kgo.Client, topic string) *Sink {
	if topic == "" {
		topic = accesslog.Topic
	}

	return &Sink{
		client: client,
		topic:  topic,
	}
}

// WriteBatch 序列化整批事件并同步等待 Kafka 确认。
func (s *Sink) WriteBatch(ctx context.Context, batchID string, events []*alsv1.AccessEvent) error {
	if len(events) == 0 {
		return nil
	}

	records := make([]*kgo.Record, 0, len(events))
	for _, event := range events {
		payload, err := proto.Marshal(event)
		if err != nil {
			return fmt.Errorf("marshal access log event: %w", err)
		}

		record := &kgo.Record{
			Topic: s.topic,
			Key:   []byte(accesslog.PartitionKey(event.GetNamespace(), event.GetRequestId())),
			Value: payload,
		}
		if batchID != "" {
			record.Headers = []kgo.RecordHeader{{Key: "ingate-batch-id", Value: []byte(batchID)}}
		}

		records = append(records, record)
	}

	if err := s.client.ProduceSync(ctx, records...).FirstErr(); err != nil {
		return fmt.Errorf("produce access log batch to Kafka: %w", err)
	}

	return nil
}
