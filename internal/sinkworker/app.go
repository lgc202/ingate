// Package sinkworker 消费 Kafka 访问日志主题，按分区独立并发完成攒批、校验、去重并写入 ClickHouse。
//
// 启动与消费链路：
//
//	Run() [app.go]
//	  ├─ loadConfig()       [config.go]     加载启动 YAML
//	  ├─ pingDependencies() [app.go]        校验 Redis 与 ClickHouse 连通性
//	  └─ consume()          [app.go]        建 Kafka 消费者组（失去分区所有权时自动重连）
//	       └─ consumerSession [worker.go]   按分区生命周期管理协程，拉取后非阻塞投递并按水位暂停/恢复单分区
//	            └─ partitionWorker [partition.go] 双触发攒批 + 有界写并发信号量：
//	                 decodePartition [decode.go] -> dedupStore [dedup.go] -> 写 ClickHouse -> 发死信 -> 提交位点
package sinkworker

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/ClickHouse/clickhouse-go/v2/lib/driver"
	"github.com/redis/go-redis/v9"
	"github.com/twmb/franz-go/pkg/kgo"

	"github.com/lgc202/ingate/internal/pkg/accesslog"
	"github.com/lgc202/ingate/internal/pkg/db/clickhouse"
	"github.com/lgc202/ingate/internal/pkg/kafka"
	logconfig "github.com/lgc202/ingate/internal/pkg/log"
	redisclient "github.com/lgc202/ingate/internal/pkg/redis"
	"github.com/lgc202/ingate/internal/sinkworker/conf"
)

const (
	consumerGroup         = "ingate-sink-worker"
	clickHousePingTimeout = 5 * time.Second
	fetchMaxWait          = 500 * time.Millisecond
	maxConcurrentWrites   = 8
)

// Run 创建依赖并按分区独立消费，同一分区按位点顺序处理。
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

	chPingTimeout := clickHousePingTimeout
	if timeout := config.GetClickhouse().GetPingTimeout().AsDuration(); timeout > 0 {
		chPingTimeout = timeout
	}

	if err := pingDependencies(ctx, dedupClient, config.GetRedis().GetPingTimeout().AsDuration(), database, chPingTimeout); err != nil {
		return err
	}

	w := &worker{
		dedup: &dedupStore{
			redis: dedupClient,
			ttl:   config.GetDedupTtl().AsDuration(),
		},
		clickhouse: database,
		logger:     logger,
		writeSem:   make(chan struct{}, maxConcurrentWrites),
	}

	return consume(ctx, kafkaOpts, w)
}

func kafkaConsumerOptions(config *conf.Bootstrap) ([]kgo.Opt, error) {
	options, err := kafka.ProducerOptions(config.GetKafka())
	if err != nil {
		return nil, err
	}

	return append(options,
		kgo.MaxBufferedRecords(4*flushBatchSize),
		kgo.MaxBufferedBytes(4*flushBatchSize*accesslog.MaxEventBytes),
		kgo.FetchMaxWait(fetchMaxWait),
		kgo.ConsumerGroup(consumerGroup),
		kgo.ConsumeTopics(accesslog.Topic),
		kgo.ConsumeStartOffset(kgo.NewOffset().AtStart()),
		kgo.ConsumeResetOffset(kgo.NoResetOffset()),
		kgo.DisableAutoCommit(),
		kgo.BlockRebalanceOnPoll(),
	), nil
}

func pingDependencies(
	ctx context.Context,
	dedupClient redis.UniversalClient,
	redisPingTimeout time.Duration,
	database driver.Conn,
	chPingTimeout time.Duration,
) error {
	redisProbe, cancelRedis := context.WithTimeout(ctx, redisPingTimeout)
	defer cancelRedis()

	if err := dedupClient.Ping(redisProbe).Err(); err != nil {
		return fmt.Errorf("ping access log deduplication store: %w", err)
	}

	clickHouseProbe, cancelClickHouse := context.WithTimeout(ctx, chPingTimeout)
	defer cancelClickHouse()

	if err := database.Ping(clickHouseProbe); err != nil {
		return fmt.Errorf("ping ClickHouse: %w", err)
	}

	return nil
}

func consume(ctx context.Context, options []kgo.Opt, w *worker) error {
	for ctx.Err() == nil {
		sessionCtx, cancelSession := context.WithCancel(ctx)
		session := w.newSession(cancelSession)
		clientOpts := append(slices.Clone(options),
			kgo.OnPartitionsAssigned(session.onAssigned),
			kgo.OnPartitionsRevoked(session.onRevoked),
			kgo.OnPartitionsLost(session.onLost),
		)

		client, err := kgo.NewClient(clientOpts...)
		if err != nil {
			cancelSession()
			return fmt.Errorf("create Kafka consumer: %w", err)
		}

		err = session.run(sessionCtx, client)
		client.CloseAllowingRebalance()
		session.abortAll()
		cancelSession()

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
