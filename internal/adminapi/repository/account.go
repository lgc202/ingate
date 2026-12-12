package repository

import (
	"context"
	"errors"
	"fmt"

	"github.com/lgc202/ingate/internal/adminapi/repository/mysql"
	"github.com/lgc202/ingate/internal/adminapi/repository/redis"
	"gorm.io/gorm"
)

var (
	// ErrAccountNotFound 表示账户不存在。
	ErrAccountNotFound = errors.New("account not found")
	// ErrAccountAlreadyExists 表示账户主键或登录名已被占用。
	ErrAccountAlreadyExists = errors.New("account already exists")
	// ErrAccountChanged 表示账户密码已被其他请求修改。
	ErrAccountChanged = errors.New("account changed")
)

// Account 表示管理员账户及其认证状态。
type Account struct {
	ID             uint64
	Username       string
	PasswordHash   string
	SessionVersion uint64
}

// Account 提供管理员账户的持久化操作。
type AccountRepository struct {
	store *mysql.Store
	cache *redis.Store
}

// NewAccount 创建 Account Repository。
func NewAccount(store *mysql.Store, cache *redis.Store) *AccountRepository {
	return &AccountRepository{store: store, cache: cache}
}

// Create 创建账户。
func (r *AccountRepository) Create(ctx context.Context, account Account) error {
	row := mysql.Account{
		ID:             account.ID,
		Username:       account.Username,
		PasswordHash:   account.PasswordHash,
		SessionVersion: account.SessionVersion,
	}
	if err := r.store.CreateAccount(ctx, row); err != nil {
		if errors.Is(err, gorm.ErrDuplicatedKey) {
			return fmt.Errorf("%w: %w", ErrAccountAlreadyExists, err)
		}

		return err
	}

	return nil
}

// Get 按主键读取账户。
func (r *AccountRepository) Get(ctx context.Context, id uint64) (Account, error) {
	row, err := r.store.GetAccount(ctx, id)
	if err != nil {
		if errors.Is(err, mysql.ErrNotFound) {
			return Account{}, fmt.Errorf("%w: %w", ErrAccountNotFound, err)
		}

		return Account{}, err
	}

	return accountFromMySQL(row), nil
}

// GetByUsername 按登录名读取账户。
func (r *AccountRepository) GetByUsername(ctx context.Context, username string) (Account, error) {
	row, err := r.store.GetAccountByUsername(ctx, username)
	if err != nil {
		if errors.Is(err, mysql.ErrNotFound) {
			return Account{}, fmt.Errorf("%w: %w", ErrAccountNotFound, err)
		}

		return Account{}, err
	}

	return accountFromMySQL(row), nil
}

// SessionVersion 从 Redis 读取当前版本，缓存缺失时锁定账户行再填充。
func (r *AccountRepository) SessionVersion(ctx context.Context, id uint64) (uint64, error) {
	version, err := r.cache.GetSessionVersion(ctx, id)
	if !errors.Is(err, redis.ErrNotFound) {
		return version, err
	}

	err = r.store.Transaction(ctx, func(tx *mysql.Store) error {
		current, err := tx.SessionVersionForUpdate(ctx, id)
		if errors.Is(err, mysql.ErrNotFound) {
			return fmt.Errorf("%w: %w", ErrAccountNotFound, err)
		}

		if err != nil {
			return err
		}

		version = current

		return r.cache.SetSessionVersion(ctx, id, current)
	})
	if err != nil {
		return 0, err
	}

	return version, nil
}

// UpdatePassword 修改账户密码；并发修改时返回 ErrAccountChanged。
func (r *AccountRepository) UpdatePassword(ctx context.Context, id uint64, oldHash, newHash string) error {
	return r.store.Transaction(ctx, func(tx *mysql.Store) error {
		updated, err := tx.UpdatePassword(ctx, id, oldHash, newHash)
		if err != nil {
			return err
		}

		if !updated {
			return ErrAccountChanged
		}

		// 提交前撤销缓存。并发填充需先获取同一个 MySQL 行锁，
		// 因此不会在撤销后重新写入旧版本。Redis 失败时回滚改密。
		return r.cache.DeleteSessionVersion(ctx, id)
	})
}

func accountFromMySQL(row mysql.Account) Account {
	return Account{
		ID:             row.ID,
		Username:       row.Username,
		PasswordHash:   row.PasswordHash,
		SessionVersion: row.SessionVersion,
	}
}
