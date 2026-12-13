package sinkworker

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/redis/go-redis/v9"
)

const (
	dedupKeyPrefix = "ingate:access-log:v1:"
	redisTimeout   = 3 * time.Second
)

// dedupStore 使用 Redis 维护访问日志的滑动去重窗口。
type dedupStore struct {
	redis redis.UniversalClient
	ttl   time.Duration
}

// unseen 返回尚未写入 ClickHouse 的事件；命中已有标记时通过 GetEx 顺手续期 TTL，
// 防止长时间重试回放期间去重窗口过期。
func (d *dedupStore) unseen(ctx context.Context, events []decodedEvent) ([]decodedEvent, error) {
	if len(events) == 0 {
		return nil, nil
	}

	lookup, cancel := context.WithTimeout(ctx, redisTimeout)
	defer cancel()

	pipe := d.redis.Pipeline()
	checks := make([]*redis.StringCmd, len(events))
	for i, event := range events {
		checks[i] = pipe.GetEx(lookup, dedupKey(event.id), d.ttl)
	}

	// Pipeline 中存在未命中键时 Exec 会返回 redis.Nil；其他错误表示连接或执行失败。
	if _, err := pipe.Exec(lookup); err != nil && !errors.Is(err, redis.Nil) {
		return nil, fmt.Errorf("read access log deduplication markers: %w", err)
	}

	fresh := make([]decodedEvent, 0, len(events))
	for i, check := range checks {
		switch err := check.Err(); {
		case errors.Is(err, redis.Nil):
			fresh = append(fresh, events[i])
		case err != nil:
			return nil, fmt.Errorf("read access log deduplication marker: %w", err)
		}
	}

	return fresh, nil
}

// markWritten 在 ClickHouse 写入确认后回写去重标记。
func (d *dedupStore) markWritten(ctx context.Context, events []decodedEvent) error {
	if len(events) == 0 {
		return nil
	}

	write, cancel := context.WithTimeout(ctx, redisTimeout)
	defer cancel()

	pipe := d.redis.Pipeline()
	for _, event := range events {
		pipe.Set(write, dedupKey(event.id), "1", d.ttl)
	}

	if _, err := pipe.Exec(write); err != nil {
		return fmt.Errorf("write access log deduplication markers: %w", err)
	}

	return nil
}

func dedupKey(eventID string) string {
	return dedupKeyPrefix + eventID
}
