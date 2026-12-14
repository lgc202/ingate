package sinkworker

import (
	"context"
	"fmt"

	"github.com/lgc202/ingate/internal/pkg/accesslog"
	pkgconf "github.com/lgc202/ingate/internal/pkg/conf"
	"github.com/lgc202/ingate/internal/pkg/db/clickhouse"
	"github.com/lgc202/ingate/internal/pkg/kafka"
	"github.com/lgc202/ingate/internal/sinkworker/conf"
)

// Migrate 迁移访问日志 ClickHouse Schema，并在配置了 Kafka 时幂等创建所需 Topic。
func Migrate(ctx context.Context, configFile string) error {
	config := new(conf.Bootstrap)
	if err := pkgconf.DecodeYAMLProto(configFile, config); err != nil {
		return fmt.Errorf("load sink worker config: %w", err)
	}

	if err := clickhouse.Migrate(ctx, config.GetClickhouse()); err != nil {
		return fmt.Errorf("migrate ClickHouse database: %w", err)
	}

	if kafkaConfig := config.GetKafka(); kafkaConfig != nil {
		specs := []kafka.TopicSpec{
			{
				Name:       accesslog.Topic,
				Partitions: accesslog.TopicPartitions,
				Configs: map[string]string{
					"cleanup.policy": "delete",
					"retention.ms":   accesslog.TopicRetentionMS,
				},
			},
			{
				Name:       accesslog.DeadLetterTopic,
				Partitions: accesslog.DeadLetterTopicPartitions,
			},
		}
		if err := kafka.EnsureTopics(ctx, kafkaConfig, specs); err != nil {
			return fmt.Errorf("ensure Kafka topics: %w", err)
		}
	}

	return nil
}
