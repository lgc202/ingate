// Package memory 提供基于进程内 1-缓冲通道的 notifier.Notifier 实现，供单机与测试使用。
package memory

import (
	"context"
	"sync"

	"github.com/lgc202/ingate/internal/pkg/notifier"
)

var _ notifier.Notifier = (*Notifier)(nil)

// Notifier 使用进程内非阻塞 1-缓冲通道广播唤醒信号。
type Notifier struct {
	mu   sync.Mutex
	subs map[chan struct{}]struct{}
}

// New 构造进程内配置变更通知器。
func New() *Notifier {
	return &Notifier{
		subs: make(map[chan struct{}]struct{}),
	}
}

// Notify 非阻塞唤醒当前全部活跃订阅者；同一订阅者的多次连续变更自动合并为一次唤醒。
func (n *Notifier) Notify(context.Context) error {
	n.mu.Lock()
	defer n.mu.Unlock()

	for ch := range n.subs {
		select {
		case ch <- struct{}{}:
		default:
		}
	}

	return nil
}

// Subscribe 注册一个唤醒通道，在 ctx 取消时自动注销并关闭通道。
func (n *Notifier) Subscribe(ctx context.Context) (<-chan struct{}, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	ch := make(chan struct{}, 1)

	n.mu.Lock()
	n.subs[ch] = struct{}{}
	n.mu.Unlock()

	go func() {
		<-ctx.Done()

		n.mu.Lock()
		delete(n.subs, ch)
		n.mu.Unlock()

		close(ch)
	}()

	return ch, nil
}
