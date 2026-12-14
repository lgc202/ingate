// Package kafka 构造原生 Kafka 客户端连接选项，不承载业务主题或缓冲策略。
package kafka

import (
	"crypto/tls"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/twmb/franz-go/pkg/kgo"
	"github.com/twmb/franz-go/pkg/sasl/scram"

	pkgconf "github.com/lgc202/ingate/internal/pkg/conf"
)

// Options 使用原生客户端配置连接与认证，调用方自行追加生产、消费或缓冲选项。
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
		kgo.SeedBrokers(config.GetBrokers()...),
		kgo.DialTimeout(5 * time.Second),
		// Kafka 的 murmur2 分区对同一个非空 key 使用固定的哈希。
		kgo.RecordPartitioner(kgo.StickyKeyPartitioner(nil)),
		kgo.RequiredAcks(kgo.AllISRAcks()),
		kgo.ProduceRequestTimeout(3 * time.Second),
		kgo.RequestTimeoutOverhead(3 * time.Second),
		kgo.RecordDeliveryTimeout(6 * time.Second),
		kgo.AllowIdempotentProduceCancellation(),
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
