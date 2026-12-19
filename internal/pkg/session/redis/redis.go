// Package redis 提供基于 Redis 与本地短 TTL 只读热缓存的精确会话映射实现。
// 当 Redis 抖动时仅命中本地热缓存返回，未命中显式返回 session.ErrDegraded，绝不伪装限流降级。
package redis

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	goredis "github.com/redis/go-redis/v9"

	"github.com/lgc202/ingate/internal/pkg/session"
	sessionmem "github.com/lgc202/ingate/internal/pkg/session/memory"
)

const (
	defaultOpTimeout     = 15 * time.Millisecond
	defaultHotCacheTTL   = 30 * time.Second
	defaultHotCacheLimit = 20_000
)

var _ session.Store = (*Store)(nil)

// Options 配置 Redis 会话映射的硬超时与本地只读热缓存上限。
type Options struct {
	OpTimeout     time.Duration
	HotCacheTTL   time.Duration
	HotCacheLimit int
}

// Store 封装 Redis 主存储与本地短 TTL 只读热缓存。
type Store struct {
	client      goredis.UniversalClient
	hotCache    session.Store
	opTimeout   time.Duration
	hotCacheTTL time.Duration
}

// New 构造带短超时与本地只读热缓存的 Redis 会话映射存储。
func New(client goredis.UniversalClient, opts Options) *Store {
	opTimeout := opts.OpTimeout
	if opTimeout <= 0 {
		opTimeout = defaultOpTimeout
	}

	hotTTL := opts.HotCacheTTL
	if hotTTL <= 0 {
		hotTTL = defaultHotCacheTTL
	}

	limit := opts.HotCacheLimit
	if limit <= 0 {
		limit = defaultHotCacheLimit
	}

	return &Store{
		client:      client,
		hotCache:    sessionmem.New(limit),
		opTimeout:   opTimeout,
		hotCacheTTL: hotTTL,
	}
}

// Put 以短硬超时（默认 15ms）同步写入 Redis 并同步刷新本地短 TTL 热缓存，消灭登录后瞬间并发穿透。
func (s *Store) Put(ctx context.Context, namespace, tokenHash string, principal session.Principal, ttl time.Duration) error {
	raw, err := json.Marshal(principal)
	if err != nil {
		return fmt.Errorf("marshal session principal: %w", err)
	}

	callCtx, cancel := context.WithTimeout(ctx, s.opTimeout)
	defer cancel()

	key := redisKey(namespace, tokenHash)
	if err := s.client.Set(callCtx, key, raw, ttl).Err(); err != nil {
		return fmt.Errorf("%w: write redis session: %w", session.ErrDegraded, err)
	}

	hotTTL := min(ttl, s.hotCacheTTL)
	if hotTTL <= 0 {
		hotTTL = s.hotCacheTTL
	}

	_ = s.hotCache.Put(ctx, namespace, tokenHash, principal, hotTTL)

	return nil
}

// Get 优先以短超时查 Redis；若 Redis 故障则降级查询本地短 TTL 只读热缓存，仍未命中返回 session.ErrDegraded。
func (s *Store) Get(ctx context.Context, namespace, tokenHash string) (session.Principal, error) {
	callCtx, cancel := context.WithTimeout(ctx, s.opTimeout)
	defer cancel()

	raw, err := s.client.Get(callCtx, redisKey(namespace, tokenHash)).Bytes()
	if err == nil {
		var p session.Principal
		if unmarshalErr := json.Unmarshal(raw, &p); unmarshalErr != nil {
			return session.Principal{}, fmt.Errorf("decode redis session principal: %w", unmarshalErr)
		}

		_ = s.hotCache.Put(ctx, namespace, tokenHash, p, s.hotCacheTTL)

		return p, nil
	}

	if errors.Is(err, goredis.Nil) {
		_ = s.hotCache.Delete(ctx, namespace, tokenHash)
		return session.Principal{}, session.ErrNotFound
	}

	// Redis 抖动：尝试本地短 TTL 只读热缓存，未命中显式返回 ErrDegraded。
	if cached, cacheErr := s.hotCache.Get(ctx, namespace, tokenHash); cacheErr == nil {
		return cached, nil
	}

	return session.Principal{}, fmt.Errorf("%w: %w", session.ErrDegraded, err)
}

// Delete 从 Redis 与本地热缓存中移除会话映射。
func (s *Store) Delete(ctx context.Context, namespace, tokenHash string) error {
	_ = s.hotCache.Delete(ctx, namespace, tokenHash)

	callCtx, cancel := context.WithTimeout(ctx, s.opTimeout)
	defer cancel()

	if err := s.client.Del(callCtx, redisKey(namespace, tokenHash)).Err(); err != nil {
		return fmt.Errorf("%w: delete redis session: %w", session.ErrDegraded, err)
	}

	return nil
}

func redisKey(namespace, tokenHash string) string {
	return "ingate:sess:v1:{" + namespace + "}:" + tokenHash
}
