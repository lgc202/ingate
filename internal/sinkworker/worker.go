package sinkworker

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/ClickHouse/clickhouse-go/v2/lib/driver"
	"github.com/twmb/franz-go/pkg/kerr"
	"github.com/twmb/franz-go/pkg/kgo"
)

const (
	initialRetry = 200 * time.Millisecond
	maxRetry     = 5 * time.Second
)

// worker 持有跨 Kafka 重连复用的共享依赖与写并发信号量。
type worker struct {
	dedup      *dedupStore
	clickhouse driver.Conn
	logger     *slog.Logger
	writeSem   chan struct{}
}

type topicPartition struct {
	topic     string
	partition int32
}

// consumerSession 管理单次 Kafka 消费者会话的分区协程与致命错误传播。
type consumerSession struct {
	worker *worker
	cancel context.CancelFunc

	mu         sync.Mutex
	partitions map[topicPartition]*partitionWorker
	fatalErr   error
}

func (w *worker) newSession(cancel context.CancelFunc) *consumerSession {
	return &consumerSession{
		worker:     w,
		cancel:     cancel,
		partitions: make(map[topicPartition]*partitionWorker),
	}
}

func (s *consumerSession) run(ctx context.Context, kafka *kgo.Client) error {
	delay := initialRetry
	for ctx.Err() == nil {
		hasRetryableErr, err := s.poll(ctx, kafka)
		if err != nil {
			return err
		}

		if !hasRetryableErr {
			delay = initialRetry
			continue
		}

		if !waitRetry(ctx, delay) {
			break
		}

		delay = min(delay*2, maxRetry)
	}

	return s.fatal()
}

func (s *consumerSession) poll(ctx context.Context, kafka *kgo.Client) (bool, error) {
	fetches := kafka.PollFetches(ctx)
	defer kafka.AllowRebalance()

	if err := s.fatal(); err != nil {
		return false, err
	}

	// 同一次拉取可能同时返回成功分区与错误分区。先投递已返回的记录，
	// 因为 franz-go 已经推进这些分区的拉取游标。
	s.dispatch(kafka, fetches)

	failures := fetches.Errors()
	var fatalErr error
	hasRetryable := false
	for _, failure := range failures {
		if ctx.Err() != nil && errors.Is(failure.Err, ctx.Err()) {
			continue
		}

		err := fmt.Errorf("poll Kafka topic %q partition %d: %w", failure.Topic, failure.Partition, failure.Err)
		if fatalFetch(failure.Err) || groupOwnershipLost(failure.Err) {
			if fatalErr == nil {
				fatalErr = err
			}

			continue
		}

		hasRetryable = true
		s.worker.logger.WarnContext(ctx, "retry access log fetch", "error", err)
	}

	if fatalErr != nil {
		s.fail(fatalErr)
		return false, fatalErr
	}

	return hasRetryable, nil
}

func (s *consumerSession) dispatch(kafka *kgo.Client, fetches kgo.Fetches) {
	var toPause map[string][]int32

	s.mu.Lock()
	fetches.EachPartition(func(partition kgo.FetchTopicPartition) {
		if len(partition.Records) == 0 {
			return
		}

		key := topicPartition{topic: partition.Topic, partition: partition.Partition}
		pw, ok := s.partitions[key]
		if !ok {
			return
		}

		if pw.queue.enqueue(partition.Records, pauseHighWater) {
			if toPause == nil {
				toPause = make(map[string][]int32)
			}

			toPause[key.topic] = append(toPause[key.topic], key.partition)
		}
	})
	s.mu.Unlock()

	if len(toPause) > 0 {
		kafka.PauseFetchPartitions(toPause)
	}
}

func (s *consumerSession) onAssigned(ctx context.Context, kafka *kgo.Client, assigned map[string][]int32) {
	s.mu.Lock()
	defer s.mu.Unlock()

	for topic, partitions := range assigned {
		for _, partition := range partitions {
			key := topicPartition{topic: topic, partition: partition}
			if _, exists := s.partitions[key]; exists {
				continue
			}

			pCtx, cancel := context.WithCancel(ctx)
			pw := &partitionWorker{
				topic:     topic,
				partition: partition,
				worker:    s.worker,
				session:   s,
				kafka:     kafka,
				queue:     newPartitionQueue(),
				cancel:    cancel,
				done:      make(chan struct{}),
			}
			s.partitions[key] = pw
			go pw.run(pCtx)
		}
	}
}

func (s *consumerSession) onRevoked(ctx context.Context, kafka *kgo.Client, revoked map[string][]int32) {
	stopped := s.detachPartitions(kafka, revoked)
	abortOnly := s.fatal() != nil

	var wg sync.WaitGroup
	for _, pw := range stopped {
		wg.Go(func() {
			if abortOnly {
				pw.abort()
				return
			}

			pw.revoke(ctx)
		})
	}

	wg.Wait()
}

func (s *consumerSession) onLost(_ context.Context, kafka *kgo.Client, lost map[string][]int32) {
	stopped := s.detachPartitions(kafka, lost)

	var wg sync.WaitGroup
	for _, pw := range stopped {
		wg.Go(func() {
			pw.abort()
		})
	}

	wg.Wait()
}

func (s *consumerSession) abortAll() {
	s.mu.Lock()
	stopped := make([]*partitionWorker, 0, len(s.partitions))
	for key, pw := range s.partitions {
		stopped = append(stopped, pw)
		delete(s.partitions, key)
	}

	s.mu.Unlock()

	var wg sync.WaitGroup
	for _, pw := range stopped {
		wg.Go(func() {
			pw.abort()
		})
	}

	wg.Wait()
}

func (s *consumerSession) detachPartitions(kafka *kgo.Client, topicPartitions map[string][]int32) []*partitionWorker {
	if len(topicPartitions) == 0 {
		return nil
	}

	// 恢复可能曾被背压暂停的分区，避免后续重新分配到同一客户端时遗留暂停状态。
	kafka.ResumeFetchPartitions(topicPartitions)

	s.mu.Lock()
	defer s.mu.Unlock()

	var stopped []*partitionWorker
	for topic, partitions := range topicPartitions {
		for _, partition := range partitions {
			key := topicPartition{topic: topic, partition: partition}
			if pw, exists := s.partitions[key]; exists {
				stopped = append(stopped, pw)
				delete(s.partitions, key)
			}
		}
	}

	return stopped
}

func (s *consumerSession) fail(err error) {
	s.mu.Lock()
	if s.fatalErr == nil {
		s.fatalErr = err
	}

	s.mu.Unlock()

	s.cancel()
}

func (s *consumerSession) fatal() error {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.fatalErr
}

func collectProduceFailures(results kgo.ProduceResults) ([]*kgo.Record, int, error) {
	var failed []*kgo.Record
	var firstErr error
	for _, result := range results {
		if result.Err != nil {
			failed = append(failed, result.Record)
			if firstErr == nil {
				firstErr = result.Err
			}
		}
	}

	return failed, len(results) - len(failed), firstErr
}

func groupOwnershipLost(err error) bool {
	return errors.Is(err, kerr.IllegalGeneration) || errors.Is(err, kerr.UnknownMemberID) ||
		errors.Is(err, kerr.RebalanceInProgress) || errors.Is(err, kerr.StaleMemberEpoch)
}

func fatalFetch(err error) bool {
	_, dataLost := errors.AsType[*kgo.ErrDataLoss](err)

	return dataLost || errors.Is(err, kgo.ErrClientClosed) || errors.Is(err, kerr.OffsetOutOfRange) ||
		errors.Is(err, kerr.FencedInstanceID) ||
		errors.Is(err, kerr.TopicAuthorizationFailed) || errors.Is(err, kerr.GroupAuthorizationFailed) ||
		errors.Is(err, kerr.ClusterAuthorizationFailed) || errors.Is(err, kerr.SaslAuthenticationFailed)
}

func waitRetry(ctx context.Context, delay time.Duration) bool {
	timer := time.NewTimer(delay)
	defer timer.Stop()

	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}
