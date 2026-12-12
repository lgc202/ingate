// Package redis 保存 Admin API 的登录态与账户会话版本缓存。
package redis

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"time"

	goredis "github.com/redis/go-redis/v9"
)

const (
	sessionKeyPrefix  = "ingate:admin-api:session:v1:"
	sessionVersionTTL = time.Minute
)

// ErrNotFound 表示登录态或缓存版本不存在或已经过期。
var ErrNotFound = errors.New("session store key not found")

// Store 使用组件持有的 Redis 客户端读写登录态。
type Store struct {
	client goredis.UniversalClient
}

// Session 是 Redis 中保存的登录态。
type Session struct {
	AccountID      uint64 `json:"account_id"`
	AccountVersion uint64 `json:"account_version"`
}

// New 使用已有 Redis 客户端创建 Store；客户端由组件负责关闭。
func New(client goredis.UniversalClient) *Store {
	return &Store{client: client}
}

// CreateSession 将登录态及其绝对过期时间原子写入 Redis。
func (s *Store) CreateSession(ctx context.Context, id string, session Session, expireTime time.Time) error {
	value, err := json.Marshal(session)
	if err != nil {
		return fmt.Errorf("encode session: %w", err)
	}

	if err := s.client.SetArgs(ctx, sessionKey(id), value, goredis.SetArgs{
		ExpireAt: expireTime,
	}).Err(); err != nil {
		return fmt.Errorf("create session: %w", err)
	}

	return nil
}

// GetSession 读取登录态。
func (s *Store) GetSession(ctx context.Context, id string) (Session, error) {
	value, err := s.client.Get(ctx, sessionKey(id)).Bytes()
	if err != nil {
		if errors.Is(err, goredis.Nil) {
			return Session{}, fmt.Errorf("%w: %w", ErrNotFound, err)
		}

		return Session{}, fmt.Errorf("get session: %w", err)
	}

	var session Session
	if err := json.Unmarshal(value, &session); err != nil {
		return Session{}, fmt.Errorf("decode session: %w", err)
	}

	return session, nil
}

// DeleteSession 删除登录态；不存在时也视为成功。
func (s *Store) DeleteSession(ctx context.Context, id string) error {
	if err := s.client.Del(ctx, sessionKey(id)).Err(); err != nil {
		return fmt.Errorf("delete session: %w", err)
	}

	return nil
}

// GetSessionVersion 获取缓存的账户会话版本。
func (s *Store) GetSessionVersion(ctx context.Context, accountID uint64) (uint64, error) {
	version, err := s.client.Get(ctx, sessionVersionKey(accountID)).Uint64()
	if errors.Is(err, goredis.Nil) {
		return 0, fmt.Errorf("%w: %w", ErrNotFound, err)
	}

	if err != nil {
		return 0, fmt.Errorf("get account session version: %w", err)
	}

	return version, nil
}

// SetSessionVersion 缓存从 MySQL 读到的账户会话版本。
func (s *Store) SetSessionVersion(ctx context.Context, accountID, version uint64) error {
	if err := s.client.Set(ctx, sessionVersionKey(accountID), version, sessionVersionTTL).Err(); err != nil {
		return fmt.Errorf("cache account session version: %w", err)
	}

	return nil
}

// DeleteSessionVersion 撤销缓存的账户会话版本。
func (s *Store) DeleteSessionVersion(ctx context.Context, accountID uint64) error {
	if err := s.client.Del(ctx, sessionVersionKey(accountID)).Err(); err != nil {
		return fmt.Errorf("invalidate account session version: %w", err)
	}

	return nil
}

func sessionKey(id string) string {
	return sessionKeyPrefix + id
}

func sessionVersionKey(accountID uint64) string {
	return "ingate:admin-api:account:" + strconv.FormatUint(accountID, 10) + ":session_version"
}
