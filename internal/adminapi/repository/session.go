package repository

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/lgc202/ingate/internal/adminapi/repository/redis"
)

// Session 表示登录态绑定的账户和密码版本。
type Session struct {
	AccountID      uint64
	AccountVersion uint64
}

// ErrSessionNotFound 表示登录态不存在或已过期。
var ErrSessionNotFound = errors.New("session not found")

// Session 提供登录态的持久化操作。
type SessionRepository struct {
	store *redis.Store
}

// NewSession 创建 Session Repository。
func NewSession(store *redis.Store) *SessionRepository {
	return &SessionRepository{store: store}
}

// Create 创建登录态。
func (r *SessionRepository) Create(ctx context.Context, id string, session Session, expireTime time.Time) error {
	return r.store.CreateSession(ctx, id, redis.Session{
		AccountID:      session.AccountID,
		AccountVersion: session.AccountVersion,
	}, expireTime)
}

// Get 读取登录态。
func (r *SessionRepository) Get(ctx context.Context, id string) (Session, error) {
	session, err := r.store.GetSession(ctx, id)
	if err != nil {
		if errors.Is(err, redis.ErrNotFound) {
			return Session{}, fmt.Errorf("%w: %w", ErrSessionNotFound, err)
		}

		return Session{}, err
	}

	return Session{
		AccountID:      session.AccountID,
		AccountVersion: session.AccountVersion,
	}, nil
}

// Delete 删除登录态。
func (r *SessionRepository) Delete(ctx context.Context, id string) error {
	return r.store.DeleteSession(ctx, id)
}
