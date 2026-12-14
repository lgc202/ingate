// Package kafka 构造原生 Kafka 客户端连接选项与 Topic 初始化工具，不承载业务缓冲策略。
package kafka

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/twmb/franz-go/pkg/kerr"
	"github.com/twmb/franz-go/pkg/kgo"
	"github.com/twmb/franz-go/pkg/kmsg"
	"github.com/twmb/franz-go/pkg/sasl/scram"

	pkgconf "github.com/lgc202/ingate/internal/pkg/conf"
)

const createTopicsTimeoutMillis = 15000

// TopicSpec 描述需要确保存在的 Kafka Topic 规格。
type TopicSpec struct {
	Name              string
	Partitions        int32
	ReplicationFactor int16
	Configs           map[string]string
}

// Options 构造通用 Kafka 连接与认证选项，供管理、消费和生产端复用。
func Options(config *pkgconf.Kafka) ([]kgo.Opt, error) {
	brokers := config.GetBrokers()
	if len(brokers) == 0 {
		return nil, errors.New("kafka brokers are required")
	}

	for i, broker := range brokers {
		if strings.TrimSpace(broker) == "" {
			return nil, fmt.Errorf("kafka broker at index %d is empty", i)
		}
	}

	if (config.GetUsername() == "") != (config.GetPassword() == "") {
		return nil, errors.New("kafka username and password must be configured together")
	}

	options := []kgo.Opt{
		kgo.SeedBrokers(brokers...),
		kgo.DialTimeout(5 * time.Second),
	}
	if config.GetTls() {
		options = append(options, kgo.DialTLSConfig(&tls.Config{MinVersion: tls.VersionTLS12}))
	}

	if config.GetUsername() != "" {
		options = append(options, kgo.SASL(scram.Auth{
			User: config.GetUsername(),
			Pass: config.GetPassword(),
		}.AsSha256Mechanism()))
	}

	return options, nil
}

// ProducerOptions 在通用连接选项之上追加生产者分区、确认与超时保证。
func ProducerOptions(config *pkgconf.Kafka) ([]kgo.Opt, error) {
	options, err := Options(config)
	if err != nil {
		return nil, err
	}

	return append(options,
		// Kafka 的 murmur2 分区对同一个非空 key 使用固定的哈希。
		kgo.RecordPartitioner(kgo.StickyKeyPartitioner(nil)),
		kgo.RequiredAcks(kgo.AllISRAcks()),
		kgo.ProduceRequestTimeout(3*time.Second),
		kgo.RequestTimeoutOverhead(3*time.Second),
		kgo.RecordDeliveryTimeout(6*time.Second),
		kgo.AllowIdempotentProduceCancellation(),
	), nil
}

// EnsureTopics 幂等创建缺失的 Kafka Topic；已存在的 Topic 视为成功。
func EnsureTopics(ctx context.Context, config *pkgconf.Kafka, specs []TopicSpec) error {
	if len(specs) == 0 {
		return nil
	}

	options, err := Options(config)
	if err != nil {
		return err
	}

	req := buildCreateTopicsRequest(specs)
	client, err := kgo.NewClient(options...)
	if err != nil {
		return fmt.Errorf("create Kafka client: %w", err)
	}

	defer client.Close()

	resp, err := req.RequestWith(ctx, client)
	if err != nil {
		return fmt.Errorf("create Kafka topics: %w", err)
	}

	for _, topic := range resp.Topics {
		if topicErr := kerr.ErrorForCode(topic.ErrorCode); topicErr != nil && !errors.Is(topicErr, kerr.TopicAlreadyExists) {
			return fmt.Errorf("create Kafka topic %q: %w", topic.Topic, topicErr)
		}
	}

	return nil
}

func buildCreateTopicsRequest(specs []TopicSpec) *kmsg.CreateTopicsRequest {
	req := kmsg.NewPtrCreateTopicsRequest()
	req.TimeoutMillis = createTopicsTimeoutMillis
	req.Topics = make([]kmsg.CreateTopicsRequestTopic, 0, len(specs))

	for _, spec := range specs {
		topic := kmsg.NewCreateTopicsRequestTopic()
		topic.Topic = spec.Name
		topic.NumPartitions = spec.Partitions
		topic.ReplicationFactor = spec.ReplicationFactor
		if topic.ReplicationFactor <= 0 {
			// -1 使用 Broker 默认副本因子，兼顾单节点开发与多节点生产集群。
			topic.ReplicationFactor = -1
		}

		for name, value := range spec.Configs {
			entry := kmsg.NewCreateTopicsRequestTopicConfig()
			entry.Name = name
			entry.Value = &value
			topic.Configs = append(topic.Configs, entry)
		}

		req.Topics = append(req.Topics, topic)
	}

	return req
}
