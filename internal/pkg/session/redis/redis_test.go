package redis_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	goredis "github.com/redis/go-redis/v9"

	"github.com/lgc202/ingate/internal/pkg/session"
	sessionredis "github.com/lgc202/ingate/internal/pkg/session/redis"
	"github.com/lgc202/ingate/internal/pkg/session/sessiontest"
)

func TestRedisStoreContract(t *testing.T) {
	t.Parallel()

	sessiontest.RunContractTests(t, func(t *testing.T) session.Store {
		mr := miniredis.RunT(t)
		client := goredis.NewClient(&goredis.Options{Addr: mr.Addr()})
		t.Cleanup(func() { _ = client.Close() })

		return sessionredis.New(client, sessionredis.Options{OpTimeout: time.Second})
	})
}

func TestRedisStoreDegradesToHotCacheAndReturnsErrDegradedOnMiss(t *testing.T) {
	t.Parallel()

	mr := miniredis.RunT(t)
	client := goredis.NewClient(&goredis.Options{Addr: mr.Addr()})
	defer func() { _ = client.Close() }()

	store := sessionredis.New(client, sessionredis.Options{
		OpTimeout:   50 * time.Millisecond,
		HotCacheTTL: time.Minute,
	})

	ctx := context.Background()
	hitHash := session.HashToken("warm-token")
	if err := store.Put(ctx, "default", hitHash, session.Principal{Namespace: "default", AccountID: "acct-warm"}, time.Minute); err != nil {
		t.Fatalf("Put() error = %v", err)
	}

	// 模拟 Redis 宕机：已预热的会话走本地热缓存返回，未预热会话显式返回 ErrDegraded。
	mr.Close()

	got, err := store.Get(ctx, "default", hitHash)
	if err != nil || got.AccountID != "acct-warm" {
		t.Fatalf("Get(warm during outage) = (%+v, %v), want acct-warm", got, err)
	}

	if _, err := store.Get(ctx, "default", session.HashToken("cold-token")); !errors.Is(err, session.ErrDegraded) {
		t.Fatalf("Get(cold during outage) error = %v, want ErrDegraded", err)
	}
}
