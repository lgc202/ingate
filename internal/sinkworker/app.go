// Package sinkworker 消费 Kafka 访问日志主题，按分区顺序完成校验、去重并批量写入 ClickHouse。
//
// 启动与消费链路：
//
//	Run() [app.go]
//	  ├─ loadConfig()       [config.go]  加载启动 YAML
//	  ├─ pingDependencies() [app.go]     校验 Redis 与 ClickHouse 连通性
//	  └─ consume()          [app.go]     建 Kafka 消费者组（失去分区所有权时自动重连）
//	       └─ worker.run()  [worker.go]  拉取批次 -> 各分区并发处理：
//	            decodePartition [decode.go] -> dedupStore [dedup.go] -> 写 ClickHouse -> 发死信 -> 提交位点
package sinkworker

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/ClickHouse/clickhouse-go/v2/lib/driver"
	"github.com/redis/go-redis/v9"
	"github.com/twmb/franz-go/pkg/kgo"

	"github.com/lgc202/ingate/internal/pkg/accesslog"
	"github.com/lgc202/ingate/internal/pkg/clickhouse"
	"github.com/lgc202/ingate/internal/pkg/kafka"
	logconfig "github.com/lgc202/ingate/internal/pkg/log"
	redisclient "github.com/lgc202/ingate/internal/pkg/redis"
	"github.com/lgc202/ingate/internal/sinkworker/conf"
)

const (
	consumerGroup         = "ingate-sink-worker"
	clickHousePingTimeout = 5 * time.Second
)

// Run 创建依赖并并发消费各分区，同一分区按位点顺序处理。
func Run(ctx context.Context, path string) (runErr error) {
	config, err := loadConfig(path)
	if err != nil {
		return err
	}

	logger, closeLog, err := logconfig.New(config.GetLog())
	if err != nil {
		return fmt.Errorf("initialize sink worker log: %w", err)
	}

	defer func() {
		if err := closeLog(); err != nil {
			runErr = errors.Join(runErr, fmt.Errorf("close sink worker log: %w", err))
		}
	}()
	logger = logger.With("service", consumerGroup)

	kafkaOpts, err := kafkaConsumerOptions(config)
	if err != nil {
		return err
	}

	dedupClient, err := redisclient.New(config.GetRedis())
	if err != nil {
		return fmt.Errorf("open access log deduplication store: %w", err)
	}

	defer func() {
		if err := dedupClient.Close(); err != nil {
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

	if err := pingDependencies(ctx, dedupClient, config.GetRedis().GetPingTimeout().AsDuration(), database); err != nil {
		return err
	}

	w := &worker{
		dedup: &dedupStore{
			redis: dedupClient,
			ttl:   config.GetDedupTtl().AsDuration(),
		},
		clickhouse: database,
		logger:     logger,
	}

	return consume(ctx, kafkaOpts, w)
}

func kafkaConsumerOptions(config *conf.Bootstrap) ([]kgo.Opt, error) {
	options, err := kafka.Options(config.GetKafka())
	if err != nil {
		return nil, err
	}

	return append(options,
		kgo.MaxBufferedRecords(2*accesslog.MaxBatchSize),
		kgo.MaxBufferedBytes(2*accesslog.MaxBatchSize*accesslog.MaxEventBytes),
		kgo.ConsumerGroup(consumerGroup),
		kgo.ConsumeTopics(accesslog.Topic),
		kgo.ConsumeStartOffset(kgo.NewOffset().AtStart()),
		kgo.ConsumeResetOffset(kgo.NoResetOffset()),
		kgo.DisableAutoCommit(),
		kgo.BlockRebalanceOnPoll(),
	), nil
}

func pingDependencies(ctx context.Context, dedupClient redis.UniversalClient, redisPingTimeout time.Duration, database driver.Conn) error {
	redisProbe, cancelRedis := context.WithTimeout(ctx, redisPingTimeout)
	defer cancelRedis()

	if err := dedupClient.Ping(redisProbe).Err(); err != nil {
		return fmt.Errorf("ping access log deduplication store: %w", err)
	}

	clickHouseProbe, cancelClickHouse := context.WithTimeout(ctx, clickHousePingTimeout)
	defer cancelClickHouse()

	if err := database.Ping(clickHouseProbe); err != nil {
		return fmt.Errorf("ping ClickHouse: %w", err)
	}

	return nil
}

func consume(ctx context.Context, options []kgo.Opt, w *worker) error {
	for ctx.Err() == nil {
		client, err := kgo.NewClient(options...)
		if err != nil {
			return fmt.Errorf("create Kafka consumer: %w", err)
		}

		err = w.run(ctx, client)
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
