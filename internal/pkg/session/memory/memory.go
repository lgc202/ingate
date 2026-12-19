// Package memory 提供带容量上限与 TTL 过期的进程内 session.Store 实现，供单机、热缓存与测试使用。
package memory

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/lgc202/ingate/internal/pkg/session"
)

const (
	defaultMaxEntries = 100_000
	defaultSessionTTL = 30 * time.Minute
)

var _ session.Store = (*Store)(nil)

type entry struct {
	principal session.Principal
	expiresAt time.Time
}

// Store 是带容量上限与 TTL 过期的进程内并发安全会话映射实现。
type Store struct {
	mu         sync.RWMutex
	entries    map[string]entry
	maxEntries int
	now        func() time.Time
}

// New 构造指定容量上限的进程内会话映射存储。
func New(maxEntries int) *Store {
	return NewWithClock(maxEntries, time.Now)
}

// NewWithClock 构造支持自定义时钟的进程内会话映射存储，供契约测试使用。
func NewWithClock(maxEntries int, now func() time.Time) *Store {
	if maxEntries <= 0 {
		maxEntries = defaultMaxEntries
	}

	if now == nil {
		now = time.Now
	}

	return &Store{
		entries:    make(map[string]entry),
		maxEntries: maxEntries,
		now:        now,
	}
}

// Put 写入或刷新不透明会话映射；达到容量上限时先清理过期项再淘汰旧项。
func (s *Store) Put(ctx context.Context, namespace, tokenHash string, principal session.Principal, ttl time.Duration) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	if namespace == "" || tokenHash == "" || principal.AccountID == "" {
		return errors.New("namespace, tokenHash and accountId are required")
	}

	if ttl <= 0 {
		ttl = defaultSessionTTL
	}

	now := s.now().UTC()
	key := storageKey(namespace, tokenHash)

	s.mu.Lock()
	defer s.mu.Unlock()

	if len(s.entries) >= s.maxEntries {
		s.evictLocked(now)
	}

	s.entries[key] = entry{
		principal: clonePrincipal(principal),
		expiresAt: now.Add(ttl),
	}

	return nil
}

// Get 读取有效会话映射；不存在或已过期返回 session.ErrNotFound。
func (s *Store) Get(ctx context.Context, namespace, tokenHash string) (session.Principal, error) {
	if err := ctx.Err(); err != nil {
		return session.Principal{}, err
	}

	if namespace == "" || tokenHash == "" {
		return session.Principal{}, session.ErrNotFound
	}

	now := s.now().UTC()
	key := storageKey(namespace, tokenHash)

	s.mu.RLock()
	item, ok := s.entries[key]
	s.mu.RUnlock()

	if !ok {
		return session.Principal{}, session.ErrNotFound
	}

	if !now.Before(item.expiresAt) {
		s.mu.Lock()
		if cur, exists := s.entries[key]; exists && !now.Before(cur.expiresAt) {
			delete(s.entries, key)
		}

		s.mu.Unlock()

		return session.Principal{}, session.ErrNotFound
	}

	return clonePrincipal(item.principal), nil
}

// Delete 删除指定会话映射。
func (s *Store) Delete(ctx context.Context, namespace, tokenHash string) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	s.mu.Lock()
	delete(s.entries, storageKey(namespace, tokenHash))
	s.mu.Unlock()

	return nil
}

func (s *Store) evictLocked(now time.Time) {
	for k, e := range s.entries {
		if !now.Before(e.expiresAt) {
			delete(s.entries, k)
		}
	}

	for k := range s.entries {
		if len(s.entries) < s.maxEntries {
			break
		}

		delete(s.entries, k)
	}
}

func storageKey(namespace, tokenHash string) string {
	return "ingate:sess:v1:" + namespace + ":" + tokenHash
}

func clonePrincipal(in session.Principal) session.Principal {
	out := in
	if len(in.Metadata) > 0 {
		out.Metadata = make(map[string]string, len(in.Metadata))
		for k, v := range in.Metadata {
			out.Metadata[k] = v
		}
	}

	return out
}
