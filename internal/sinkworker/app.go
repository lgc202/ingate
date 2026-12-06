// Package sinkworker 将 Kafka 访问日志去重后写入 ClickHouse。
package sinkworker

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"time"

	"github.com/twmb/franz-go/pkg/kgo"

	"github.com/lgc202/ingate/internal/pkg/accesslog"
	"github.com/lgc202/ingate/internal/pkg/accesslog/clickhouse"
	"github.com/lgc202/ingate/internal/pkg/accesslog/kafka"
	redisclient "github.com/lgc202/ingate/internal/pkg/redis"
)

const consumerGroup = "ingate-sink-worker"

// Run 创建依赖并顺序处理分区批次，直到停止或出现需要重投的错误。
func Run(ctx context.Context, path string) (runErr error) {
	config, err := loadConfig(path)
	if err != nil {
		return err
	}

	options, err := kafka.Options(config.GetKafka())
	if err != nil {
		return err
	}

	redis, err := redisclient.New(redisConfig(config.GetRedis()))
	if err != nil {
		return fmt.Errorf("open access log deduplication store: %w", err)
	}

	defer func() {
		if err := redis.Close(); err != nil {
			runErr = errors.Join(runErr, fmt.Errorf("close access log deduplication store: %w", err))
		}
	}()

	database, err := clickhouse.Open(config.GetClickhouse())
	if err != nil {
		return fmt.Errorf("open ClickHouse: %w", err)
	}

	defer func() {
		if err := database.Close(); err != nil {
			runErr = errors.Join(runErr, fmt.Errorf("close ClickHouse: %w", err))
		}
	}()

	probe, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	if err := redis.Ping(probe).Err(); err != nil {
		return fmt.Errorf("ping access log deduplication store: %w", err)
	}

	if err := database.Ping(probe); err != nil {
		return fmt.Errorf("ping ClickHouse: %w", err)
	}

	options = append(options,
		kgo.ConsumerGroup(consumerGroup),
		kgo.ConsumeTopics(accesslog.Topic),
		kgo.ConsumeStartOffset(kgo.NewOffset().AtStart()),
		kgo.ConsumeResetOffset(kgo.NoResetOffset()),
		kgo.DisableAutoCommit(),
		kgo.BlockRebalanceOnPoll(),
		kgo.AllowIdempotentProduceCancellation(),
	)
	client, err := kgo.NewClient(options...)
	if err != nil {
		return fmt.Errorf("create Kafka consumer: %w", err)
	}

	defer client.CloseAllowingRebalance()

	worker := worker{
		kafka: client, database: database, redis: redis, ttl: config.GetDedupTtl().AsDuration(),
		logger: slog.New(slog.NewJSONHandler(os.Stdout, nil)).With("service", consumerGroup),
	}

	return worker.run(ctx)
}
