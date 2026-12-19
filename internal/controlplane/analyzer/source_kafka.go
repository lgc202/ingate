package analyzer

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/twmb/franz-go/pkg/kgo"
	"google.golang.org/protobuf/proto"

	"github.com/lgc202/ingate/internal/pkg/accesslog"
	alsv1 "github.com/lgc202/ingate/internal/pkg/rpc/gen/als/v1"
)

const defaultKafkaMaxRecords = 512

// KafkaSource 消费 Kafka 访问日志主 Topic，支持多 analyzer 实例按分区水平分片扩展。
type KafkaSource struct {
	cluster string
	client  *kgo.Client
}

// NewKafkaSource 创建基于 franz-go 消费组的 Kafka 事件拉取源。
func NewKafkaSource(cluster string, brokers []string, group, topic string) (*KafkaSource, error) {
	if len(brokers) == 0 {
		return nil, errors.New("kafka brokers are required")
	}

	if strings.TrimSpace(group) == "" {
		group = "ingate-analyzer"
	}

	if strings.TrimSpace(topic) == "" {
		topic = accesslog.Topic
	}

	client, err := kgo.NewClient(
		kgo.SeedBrokers(brokers...),
		kgo.ConsumerGroup(group),
		kgo.ConsumeTopics(topic),
	)
	if err != nil {
		return nil, fmt.Errorf("create analyzer kafka client: %w", err)
	}

	return &KafkaSource{
		cluster: cluster,
		client:  client,
	}, nil
}

// Fetch 拉取一批 Kafka 访问日志事件并解码为分析器标准事件。
func (s *KafkaSource) Fetch(ctx context.Context) ([]Event, error) {
	if s.client == nil {
		return nil, nil
	}

	pollCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()

	fetches := s.client.PollRecords(pollCtx, defaultKafkaMaxRecords)
	if errs := fetches.Errors(); len(errs) > 0 {
		if errors.Is(errs[0].Err, context.DeadlineExceeded) || errors.Is(errs[0].Err, context.Canceled) {
			return nil, nil
		}

		return nil, fmt.Errorf("poll kafka records: %w", errs[0].Err)
	}

	var events []Event
	iter := fetches.RecordIter()
	for !iter.Done() {
		rec := iter.Next()
		var pb alsv1.AccessEvent
		if err := proto.Unmarshal(rec.Value, &pb); err != nil {
			continue
		}

		if ev, ok := eventFromProto(s.cluster, &pb); ok {
			events = append(events, ev)
		}
	}

	return events, nil
}

// Close 关闭底层 Kafka 消费者连接（由组合根 defer 释放）。
func (s *KafkaSource) Close() {
	if s.client != nil {
		s.client.Close()
	}
}

func eventFromProto(cluster string, pb *alsv1.AccessEvent) (Event, bool) {
	if pb == nil {
		return Event{}, false
	}

	ts := time.Now().UTC()
	if pb.GetStartTime() != nil && pb.GetStartTime().IsValid() {
		ts = pb.GetStartTime().AsTime().UTC()
	}

	if al := pb.GetAccessLog(); al != nil {
		host := al.GetRouteName()
		if host == "" {
			host = al.GetUpstreamCluster()
		}

		return Event{
			Cluster:    cluster,
			Namespace:  pb.GetNamespace(),
			Host:       host,
			Method:     al.GetMethod(),
			Path:       al.GetPath(),
			StatusCode: al.GetStatusCode(),
			OccurredAt: ts,
		}, true
	}

	if ml := pb.GetModelLog(); ml != nil {
		return Event{
			Cluster:    cluster,
			Namespace:  pb.GetNamespace(),
			Host:       ml.GetRouteName(),
			Method:     "POST",
			Path:       "/v1/chat/completions",
			Principal:  ml.GetConsumerName(),
			OccurredAt: ts,
		}, true
	}

	if mcp := pb.GetMcpLog(); mcp != nil {
		return Event{
			Cluster:    cluster,
			Namespace:  pb.GetNamespace(),
			Host:       mcp.GetRouteName(),
			Method:     "POST",
			Path:       "/mcp/" + mcp.GetMcpMethod(),
			StatusCode: mcp.GetStatusCode(),
			Principal:  mcp.GetConsumerName(),
			OccurredAt: ts,
		}, true
	}

	return Event{}, false
}
