package redis

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	goredis "github.com/redis/go-redis/v9"
)

const sessionVersionTTL = time.Minute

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

func sessionVersionKey(accountID uint64) string {
	return "ingate:admin-api:account:" + strconv.FormatUint(accountID, 10) + ":session_version"
}
