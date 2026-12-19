// Package pg 提供基于 PostgreSQL LISTEN/NOTIFY 的跨副本配置变更唤醒器。
package pg

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/lgc202/ingate/internal/pkg/notifier"
)

const (
	defaultChannel         = "ingate_config_changed"
	defaultReconnectDelay  = time.Second
	maxReconnectBackoff    = 10 * time.Second
	notifyPayloadHeartbeat = "changed"
)

var _ notifier.Notifier = (*Notifier)(nil)

// Notifier 使用 PostgreSQL LISTEN/NOTIFY 广播和监听配置变更信号。
type Notifier struct {
	pool    *pgxpool.Pool
	channel string
	logger  *slog.Logger
}

// New 构造基于 PostgreSQL 连接池的变更通知器。
func New(pool *pgxpool.Pool, channel string, logger *slog.Logger) *Notifier {
	if channel == "" {
		channel = defaultChannel
	}

	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}

	return &Notifier{
		pool:    pool,
		channel: channel,
		logger:  logger,
	}
}

// NotifyTx 在既有数据库事务内发送 pg_notify，随事务原子提交或回滚。
func NotifyTx(ctx context.Context, tx pgx.Tx, channel, payload string) error {
	if channel == "" {
		channel = defaultChannel
	}

	if payload == "" {
		payload = notifyPayloadHeartbeat
	}

	if _, err := tx.Exec(ctx, "SELECT pg_notify($1, $2)", channel, payload); err != nil {
		return fmt.Errorf("send PostgreSQL notification: %w", err)
	}

	return nil
}

// Channel 返回当前监听与发布的频道名称。
func (n *Notifier) Channel() string {
	return n.channel
}

// Notify 通过独立查询发送一条唤醒信号。
func (n *Notifier) Notify(ctx context.Context) error {
	if _, err := n.pool.Exec(ctx, "SELECT pg_notify($1, $2)", n.channel, notifyPayloadHeartbeat); err != nil {
		return fmt.Errorf("send PostgreSQL notification: %w", err)
	}

	return nil
}

// Subscribe 独占一条池连接执行 LISTEN 并将收到的通知合并投递到 1-缓冲通道。
// 连接异常时自动退避重连，并在重连成功后主动发出一次补齐唤醒信号。
func (n *Notifier) Subscribe(ctx context.Context) (<-chan struct{}, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	ch := make(chan struct{}, 1)
	go n.listenLoop(ctx, ch)

	return ch, nil
}

func (n *Notifier) listenLoop(ctx context.Context, ch chan<- struct{}) {
	defer close(ch)

	backoff := defaultReconnectDelay
	reconnected := false

	for ctx.Err() == nil {
		err := n.listenOnce(ctx, ch, reconnected)
		if ctx.Err() != nil {
			return
		}

		reconnected = true
		n.logger.WarnContext(ctx, "PostgreSQL LISTEN disconnected, reconnecting", "channel", n.channel, "error", err)

		timer := time.NewTimer(backoff)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}

		backoff = min(backoff*2, maxReconnectBackoff)
	}
}

func (n *Notifier) listenOnce(ctx context.Context, ch chan<- struct{}, emitOnReady bool) error {
	conn, err := n.pool.Acquire(ctx)
	if err != nil {
		return fmt.Errorf("acquire PostgreSQL LISTEN connection: %w", err)
	}

	defer conn.Release()

	listenSQL := "LISTEN " + pgx.Identifier{n.channel}.Sanitize()
	if _, err := conn.Exec(ctx, listenSQL); err != nil {
		return fmt.Errorf("listen on channel %q: %w", n.channel, err)
	}

	if emitOnReady {
		signalWakeup(ch)
	}

	for {
		if _, err := conn.Conn().WaitForNotification(ctx); err != nil {
			if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
				return err
			}

			return fmt.Errorf("wait for PostgreSQL notification: %w", err)
		}

		signalWakeup(ch)
	}
}

func signalWakeup(ch chan<- struct{}) {
	select {
	case ch <- struct{}{}:
	default:
	}
}
