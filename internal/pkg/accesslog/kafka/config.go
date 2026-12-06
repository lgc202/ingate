// Package kafka 提供访问日志组件共用的 Kafka 连接选项。
package kafka

import (
	"crypto/tls"
	"errors"
	"time"

	"github.com/twmb/franz-go/pkg/kgo"
	"github.com/twmb/franz-go/pkg/sasl/scram"

	"github.com/lgc202/ingate/internal/pkg/accesslog"
	"github.com/lgc202/ingate/internal/pkg/accesslog/conf"
)

// Options 使用原生客户端配置连接。各进程自行添加生产或消费选项。
func Options(config *conf.Kafka) ([]kgo.Opt, error) {
	if (config.GetUsername() == "") != (config.GetPassword() == "") {
		return nil, errors.New("kafka username and password must be configured together")
	}

	options := []kgo.Opt{
		kgo.SeedBrokers(config.GetBrokers()...),
		kgo.DialTimeout(5 * time.Second),
		// Kafka 的 murmur2 分区对同一个非空 key 使用固定的哈希。
		kgo.RecordPartitioner(kgo.StickyKeyPartitioner(nil)),
		kgo.RequiredAcks(kgo.AllISRAcks()),
		kgo.MaxBufferedRecords(2 * accesslog.MaxBatchSize),
		kgo.MaxBufferedBytes(2 * accesslog.MaxBatchSize * accesslog.MaxEventBytes),
		kgo.ProduceRequestTimeout(3 * time.Second),
		kgo.RequestTimeoutOverhead(3 * time.Second),
		kgo.RecordDeliveryTimeout(6 * time.Second),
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
