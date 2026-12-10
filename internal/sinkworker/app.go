// Package sinkworker 将 Kafka 访问日志去重后写入 ClickHouse。
package sinkworker

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/twmb/franz-go/pkg/kgo"

	alsv1 "github.com/lgc202/ingate/api/als/v1"
	"github.com/lgc202/ingate/internal/pkg/accesslog"
	"github.com/lgc202/ingate/internal/pkg/accesslog/clickhouse"
	"github.com/lgc202/ingate/internal/pkg/accesslog/kafka"
	pkgconf "github.com/lgc202/ingate/internal/pkg/conf"
	logconfig "github.com/lgc202/ingate/internal/pkg/log"
	redisclient "github.com/lgc202/ingate/internal/pkg/redis"
)

const consumerGroup = "ingate-sink-worker"

// Run 创建依赖并并发消费各分区，同一分区按位点顺序处理。
func Run(ctx context.Context, path string) (runErr error) {
	config, err := loadConfig(path)
	if err != nil {
		return err
	}

	logger, closeLog, err := logconfig.New(pkgconf.ToLogConfig(config.GetLog()))
	if err != nil {
		return fmt.Errorf("initialize sink worker log: %w", err)
	}

	defer func() {
		if err := closeLog(); err != nil {
			runErr = errors.Join(runErr, fmt.Errorf("close sink worker log: %w", err))
		}
	}()
	logger = logger.With("service", consumerGroup)

	options, err := kafka.Options(config.GetKafka())
	if err != nil {
		return err
	}

	redis, err := redisclient.New(pkgconf.ToRedisConfig(config.GetRedis()))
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

	redisProbe, cancelRedisProbe := context.WithTimeout(ctx, config.GetRedis().GetPingTimeout().AsDuration())
	redisPing := redis.Ping(redisProbe)
	cancelRedisProbe()
	if err := redisPing.Err(); err != nil {
		return fmt.Errorf("ping access log deduplication store: %w", err)
	}

	clickHouseProbe, cancelClickHouseProbe := context.WithTimeout(ctx, 5*time.Second)
	if err := database.Ping(clickHouseProbe); err != nil {
		cancelClickHouseProbe()
		return fmt.Errorf("ping ClickHouse: %w", err)
	}

	cancelClickHouseProbe()

	options = append(options,
		kgo.ConsumerGroup(consumerGroup),
		kgo.ConsumeTopics(accesslog.Topic),
		kgo.ConsumeStartOffset(kgo.NewOffset().AtStart()),
		kgo.ConsumeResetOffset(kgo.NoResetOffset()),
		kgo.DisableAutoCommit(),
		kgo.BlockRebalanceOnPoll(),
		kgo.AllowIdempotentProduceCancellation(),
	)
	w := worker{
		redis: redis, ttl: config.GetDedupTtl().AsDuration(), logger: logger,
		writeEvents: func(ctx context.Context, events []*alsv1.AccessEvent) error {
			return clickhouse.WriteEvents(ctx, database, events)
		},
	}

	return consume(ctx, options, &w)
}

func consume(ctx context.Context, options []kgo.Opt, w *worker) error {
	for ctx.Err() == nil {
		client, err := kgo.NewClient(options...)
		if err != nil {
			return fmt.Errorf("create Kafka consumer: %w", err)
		}

		w.kafka = client
		err = w.run(ctx)
		client.CloseAllowingRebalance()

		if !groupOwnershipLost(err) {
			return err
		}

		w.logger.WarnContext(ctx, "rejoin access log consumer group", "error", err)
		if !waitRetry(ctx, initialRetry) {
			break
		}
	}

	return nil
}
