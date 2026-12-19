// Package notifiertest 提供跨 Notifier 实现复用的行为契约测试套件。
package notifiertest

import (
	"context"
	"testing"
	"time"

	"github.com/lgc202/ingate/internal/pkg/notifier"
)

// Run 对任意 Notifier 实现执行统一的行为契约测试。
func Run(t *testing.T, n notifier.Notifier) {
	t.Helper()

	t.Run("notifies active subscriber and coalesces bursts", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()

		ch, err := n.Subscribe(ctx)
		if err != nil {
			t.Fatalf("Subscribe() error = %v", err)
		}

		for range 3 {
			if err := n.Notify(t.Context()); err != nil {
				t.Fatalf("Notify() error = %v", err)
			}
		}

		select {
		case _, ok := <-ch:
			if !ok {
				t.Fatal("subscription channel closed unexpectedly")
			}
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for change notification")
		}
	})

	t.Run("closes subscription channel on context cancel", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		ch, err := n.Subscribe(ctx)
		if err != nil {
			t.Fatalf("Subscribe() error = %v", err)
		}

		cancel()

		deadline := time.After(2 * time.Second)
		for {
			select {
			case _, ok := <-ch:
				if !ok {
					return
				}
			case <-deadline:
				t.Fatal("timed out waiting for subscription channel close")
			}
		}
	})

	t.Run("rejects canceled subscribe context", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		cancel()

		if _, err := n.Subscribe(ctx); err == nil {
			t.Fatal("Subscribe(canceled) error = nil, want context error")
		}
	})
}
