package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/lgc202/ingate/internal/adminapi/errno"
	"github.com/lgc202/ingate/internal/adminapi/types"
)

// Account 提供管理员账户的 MySQL 持久化与会话版本缓存一致性操作。
type Account struct {
	db       *gorm.DB
	sessions *Session
}

type accountRow struct {
	ID             uint64    `gorm:"column:id;primaryKey;autoIncrement"`
	Username       string    `gorm:"column:username"`
	PasswordHash   string    `gorm:"column:password_hash"`
	SessionVersion uint64    `gorm:"column:session_version"`
	CreatedAt      time.Time `gorm:"column:created_at;autoCreateTime"`
	UpdatedAt      time.Time `gorm:"column:updated_at;autoCreateTime;autoUpdateTime"`
}

func (accountRow) TableName() string {
	return "accounts"
}

// NewAccounts 创建 Account 存储门面。
func NewAccounts(db *gorm.DB, sessions *Session) *Account {
	return &Account{db: db, sessions: sessions}
}

// Create 创建账户。
func (a *Account) Create(ctx context.Context, account types.Account) error {
	row := accountRow{
		ID:             account.ID,
		Username:       account.Username,
		PasswordHash:   account.PasswordHash,
		SessionVersion: account.SessionVersion,
	}
	if err := a.db.WithContext(ctx).Create(&row).Error; err != nil {
		if errors.Is(err, gorm.ErrDuplicatedKey) {
			return fmt.Errorf("%w: %w", errno.ErrAlreadyExists, err)
		}

		return err
	}

	return nil
}

// Get 按主键读取账户。
func (a *Account) Get(ctx context.Context, id uint64) (types.Account, error) {
	var row accountRow
	if err := a.db.WithContext(ctx).First(&row, "id = ?", id).Error; err != nil {
		return types.Account{}, accountReadError(err)
	}

	return accountFromRow(row), nil
}

// GetByUsername 按登录名读取账户。
func (a *Account) GetByUsername(ctx context.Context, username string) (types.Account, error) {
	var row accountRow
	if err := a.db.WithContext(ctx).Where("username = ?", username).First(&row).Error; err != nil {
		return types.Account{}, accountReadError(err)
	}

	return accountFromRow(row), nil
}

// SessionVersion 从 Redis 读取当前版本，缓存缺失时锁定账户行再填充。
func (a *Account) SessionVersion(ctx context.Context, id uint64) (uint64, error) {
	version, err := a.sessions.getAccountVersion(ctx, id)
	if !errors.Is(err, errno.ErrNotFound) {
		return version, err
	}

	err = a.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var row accountRow
		err := tx.Select("session_version").
			Clauses(clause.Locking{Strength: "UPDATE"}).
			Take(&row, "id = ?", id).Error
		if err != nil {
			return accountReadError(err)
		}

		version = row.SessionVersion

		return a.sessions.setAccountVersion(ctx, id, row.SessionVersion)
	})
	if err != nil {
		return 0, err
	}

	return version, nil
}

// UpdatePassword 原子更新密码哈希和会话版本并撤销缓存；并发修改时返回 errno.ErrConflict。
func (a *Account) UpdatePassword(ctx context.Context, id uint64, oldHash, newHash string) error {
	return a.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		result := tx.Model(&accountRow{}).
			Where("id = ? AND password_hash = ?", id, oldHash).
			Updates(map[string]any{
				"password_hash":   newHash,
				"session_version": gorm.Expr("session_version + 1"),
			})
		if result.Error != nil {
			return result.Error
		}

		if result.RowsAffected != 1 {
			return errno.ErrConflict
		}

		// 提交前撤销缓存。并发填充需先获取同一个 MySQL 行锁，
		// 因此不会在撤销后重新写入旧版本。Redis 失败时回滚改密。
		return a.sessions.deleteAccountVersion(ctx, id)
	})
}

func accountReadError(err error) error {
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return fmt.Errorf("%w: %w", errno.ErrNotFound, err)
	}

	return err
}

func accountFromRow(row accountRow) types.Account {
	return types.Account{
		ID:             row.ID,
		Username:       row.Username,
		PasswordHash:   row.PasswordHash,
		SessionVersion: row.SessionVersion,
	}
}
