// Package redis 提供基于 Redis Pub/Sub 的跨副本配置变更唤醒器。
package redis

import (
	"context"
	"fmt"
	"log/slog"

	goredis "github.com/redis/go-redis/v9"

	"github.com/lgc202/ingate/internal/pkg/notifier"
)

const defaultChannel = "ingate:config:changed"

var _ notifier.Notifier = (*Notifier)(nil)

// Notifier 使用 Redis Pub/Sub 广播和接收配置变更唤醒信号。
type Notifier struct {
	client  goredis.UniversalClient
	channel string
	logger  *slog.Logger
}

// New 构造基于 Redis 客户端的配置变更通知器。
func New(client goredis.UniversalClient, channel string, logger *slog.Logger) *Notifier {
	if channel == "" {
		channel = defaultChannel
	}

	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}

	return &Notifier{
		client:  client,
		channel: channel,
		logger:  logger,
	}
}

// Notify 向 Redis 频道发布一条唤醒消息。
func (n *Notifier) Notify(ctx context.Context) error {
	if err := n.client.Publish(ctx, n.channel, "1").Err(); err != nil {
		return fmt.Errorf("publish Redis config notification: %w", err)
	}

	return nil
}

// Subscribe 订阅 Redis 频道并将消息合并投递到 1-缓冲唤醒通道。
func (n *Notifier) Subscribe(ctx context.Context) (<-chan struct{}, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	pubsub := n.client.Subscribe(ctx, n.channel)
	if _, err := pubsub.Receive(ctx); err != nil {
		_ = pubsub.Close()

		return nil, fmt.Errorf("subscribe Redis config channel %q: %w", n.channel, err)
	}

	ch := make(chan struct{}, 1)
	msgCh := pubsub.Channel()

	go func() {
		defer close(ch)
		defer func() {
			if err := pubsub.Close(); err != nil {
				n.logger.Warn("close Redis config subscription", "channel", n.channel, "error", err)
			}
		}()

		for {
			select {
			case <-ctx.Done():
				return
			case _, ok := <-msgCh:
				if !ok {
					return
				}

				select {
				case ch <- struct{}{}:
				default:
				}
			}
		}
	}()

	return ch, nil
}
