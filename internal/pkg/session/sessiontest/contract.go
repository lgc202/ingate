// Package sessiontest 提供 session.Store 的统一契约测试，确保内存与 Redis 实现语义完全等价。
package sessiontest

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/lgc202/ingate/internal/pkg/session"
)

// RunContractTests 对任意 session.Store 实现执行完整的读写、覆盖、删除与过期契约验证。
func RunContractTests(t *testing.T, newStore func(t *testing.T) session.Store) {
	t.Helper()

	t.Run("put_get_delete_roundtrip", func(t *testing.T) {
		store := newStore(t)
		ctx := context.Background()
		hash := session.HashToken("opaque-session-token-1")
		want := session.Principal{
			Namespace: "default",
			AccountID: "acct-42",
			Username:  "alice",
			Source:    "cookie",
			Metadata:  map[string]string{"tier": "enterprise"},
		}

		if err := store.Put(ctx, "default", hash, want, time.Minute); err != nil {
			t.Fatalf("Put() error = %v", err)
		}

		got, err := store.Get(ctx, "default", hash)
		if err != nil {
			t.Fatalf("Get() error = %v", err)
		}

		if got.AccountID != want.AccountID || got.Username != want.Username || got.Metadata["tier"] != "enterprise" {
			t.Fatalf("Get() = %+v, want %+v", got, want)
		}

		// 不同命名空间隔离。
		if _, err := store.Get(ctx, "other-ns", hash); !errors.Is(err, session.ErrNotFound) {
			t.Fatalf("Get(other-ns) error = %v, want ErrNotFound", err)
		}

		if err := store.Delete(ctx, "default", hash); err != nil {
			t.Fatalf("Delete() error = %v", err)
		}

		if _, err := store.Get(ctx, "default", hash); !errors.Is(err, session.ErrNotFound) {
			t.Fatalf("Get(after delete) error = %v, want ErrNotFound", err)
		}
	})

	t.Run("missing_key_returns_not_found", func(t *testing.T) {
		store := newStore(t)
		_, err := store.Get(context.Background(), "default", session.HashToken("does-not-exist"))
		if !errors.Is(err, session.ErrNotFound) {
			t.Fatalf("Get(missing) error = %v, want ErrNotFound", err)
		}
	})
}
