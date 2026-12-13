package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"time"

	goredis "github.com/redis/go-redis/v9"

	"github.com/lgc202/ingate/internal/adminapi/errno"
	"github.com/lgc202/ingate/internal/adminapi/types"
)

const (
	sessionKeyPrefix  = "ingate:admin-api:session:v1:"
	sessionVersionTTL = time.Minute
)

// Session 使用 Redis 保存登录态与账户会话版本缓存。
type Session struct {
	client goredis.UniversalClient
}

type sessionRecord struct {
	AccountID      uint64 `json:"account_id"`
	AccountVersion uint64 `json:"account_version"`
}

// NewSessions 使用已有 Redis 客户端创建 Session 存储；客户端由调用方负责关闭。
func NewSessions(client goredis.UniversalClient) *Session {
	return &Session{client: client}
}

// Create 将登录态及其绝对过期时间原子写入 Redis。
func (s *Session) Create(ctx context.Context, id string, session types.Session, expireTime time.Time) error {
	value, err := json.Marshal(sessionRecord{
		AccountID:      session.AccountID,
		AccountVersion: session.AccountVersion,
	})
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

// Get 读取登录态。
func (s *Session) Get(ctx context.Context, id string) (types.Session, error) {
	value, err := s.client.Get(ctx, sessionKey(id)).Bytes()
	if err != nil {
		if errors.Is(err, goredis.Nil) {
			return types.Session{}, fmt.Errorf("%w: %w", errno.ErrNotFound, err)
		}

		return types.Session{}, fmt.Errorf("get session: %w", err)
	}

	var record sessionRecord
	if err := json.Unmarshal(value, &record); err != nil {
		return types.Session{}, fmt.Errorf("decode session: %w", err)
	}

	return types.Session{
		AccountID:      record.AccountID,
		AccountVersion: record.AccountVersion,
	}, nil
}

// Delete 删除登录态；不存在时也视为成功。
func (s *Session) Delete(ctx context.Context, id string) error {
	if err := s.client.Del(ctx, sessionKey(id)).Err(); err != nil {
		return fmt.Errorf("delete session: %w", err)
	}

	return nil
}

func (s *Session) getAccountVersion(ctx context.Context, accountID uint64) (uint64, error) {
	version, err := s.client.Get(ctx, sessionVersionKey(accountID)).Uint64()
	if errors.Is(err, goredis.Nil) {
		return 0, fmt.Errorf("%w: %w", errno.ErrNotFound, err)
	}

	if err != nil {
		return 0, fmt.Errorf("get account session version: %w", err)
	}

	return version, nil
}

func (s *Session) setAccountVersion(ctx context.Context, accountID, version uint64) error {
	if err := s.client.Set(ctx, sessionVersionKey(accountID), version, sessionVersionTTL).Err(); err != nil {
		return fmt.Errorf("cache account session version: %w", err)
	}

	return nil
}

func (s *Session) deleteAccountVersion(ctx context.Context, accountID uint64) error {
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
