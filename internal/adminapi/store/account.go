package store

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/lgc202/ingate/internal/adminapi/errno"
	"github.com/lgc202/ingate/internal/adminapi/types"
	"github.com/lgc202/ingate/internal/pkg/db/postgres"
	dbgen "github.com/lgc202/ingate/internal/pkg/db/postgres/gen"
)

const pgUniqueViolation = "23505"

// Account 提供管理员账户的 PostgreSQL 持久化与会话版本缓存一致性操作。
type Account struct {
	pool     postgres.Pool
	queries  *dbgen.Queries
	sessions *Session
}

// NewAccounts 创建 Account 存储门面。
func NewAccounts(pool postgres.Pool, sessions *Session) *Account {
	return &Account{pool: pool, queries: dbgen.New(pool), sessions: sessions}
}

// Create 创建账户。
func (a *Account) Create(ctx context.Context, account types.Account) error {
	var err error
	if account.ID != 0 {
		err = a.queries.CreateAccountWithID(ctx, dbgen.CreateAccountWithIDParams{
			ID:             int64(account.ID),
			Username:       account.Username,
			PasswordHash:   account.PasswordHash,
			SessionVersion: int64(account.SessionVersion),
		})
	} else {
		err = a.queries.CreateAccount(ctx, dbgen.CreateAccountParams{
			Username:       account.Username,
			PasswordHash:   account.PasswordHash,
			SessionVersion: int64(account.SessionVersion),
		})
	}

	if err != nil {
		if pgErr, ok := errors.AsType[*pgconn.PgError](err); ok && pgErr.Code == pgUniqueViolation {
			return fmt.Errorf("%w: %w", errno.ErrAlreadyExists, err)
		}

		return err
	}

	return nil
}

// Get 按主键读取账户。
func (a *Account) Get(ctx context.Context, id uint64) (types.Account, error) {
	row, err := a.queries.GetAccount(ctx, int64(id))
	if err != nil {
		return types.Account{}, translateDBError(err)
	}

	return accountFromDB(row), nil
}

// GetByUsername 按登录名读取账户。
func (a *Account) GetByUsername(ctx context.Context, username string) (types.Account, error) {
	row, err := a.queries.GetAccountByUsername(ctx, username)
	if err != nil {
		return types.Account{}, translateDBError(err)
	}

	return accountFromDB(row), nil
}

// SessionVersion 从 Redis 读取当前版本，缓存缺失时锁定账户行再填充。
func (a *Account) SessionVersion(ctx context.Context, id uint64) (uint64, error) {
	version, err := a.sessions.getAccountVersion(ctx, id)
	if !errors.Is(err, errno.ErrNotFound) {
		return version, err
	}

	err = postgres.InTx(ctx, a.pool, func(q *dbgen.Queries) error {
		locked, err := q.LockAccountSessionVersion(ctx, int64(id))
		if err != nil {
			return translateDBError(err)
		}

		version = uint64(locked)

		return a.sessions.setAccountVersion(ctx, id, version)
	})
	if err != nil {
		return 0, err
	}

	return version, nil
}

// UpdatePassword 原子更新密码哈希和会话版本并撤销缓存；并发修改时返回 errno.ErrConflict。
func (a *Account) UpdatePassword(ctx context.Context, id uint64, oldHash, newHash string) error {
	return postgres.InTx(ctx, a.pool, func(q *dbgen.Queries) error {
		affected, err := q.UpdateAccountPassword(ctx, dbgen.UpdateAccountPasswordParams{
			NewHash: newHash,
			ID:      int64(id),
			OldHash: oldHash,
		})
		if err != nil {
			return err
		}

		if affected != 1 {
			return errno.ErrConflict
		}

		// 提交前撤销缓存。并发填充需先获取同一个 PostgreSQL 行锁，
		// 因此不会在撤销后重新写入旧版本。Redis 失败时回滚改密。
		return a.sessions.deleteAccountVersion(ctx, id)
	})
}

func accountFromDB(row dbgen.Account) types.Account {
	return types.Account{
		ID:             uint64(row.ID),
		Username:       row.Username,
		PasswordHash:   row.PasswordHash,
		SessionVersion: uint64(row.SessionVersion),
	}
}
