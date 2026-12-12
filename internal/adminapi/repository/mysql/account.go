// Package mysql 保存 Admin API 的管理员账户。
package mysql

import (
	"context"
	"errors"
	"fmt"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// ErrNotFound 表示账户记录不存在。
var ErrNotFound = errors.New("account not found in MySQL")

// Store 使用注入的 GORM 客户端访问管理员账户。
type Store struct {
	db *gorm.DB
}

// Account 对应 MySQL accounts 表中的完整记录。
type Account struct {
	ID             uint64    `gorm:"column:id;primaryKey;autoIncrement"`
	Username       string    `gorm:"column:username"`
	PasswordHash   string    `gorm:"column:password_hash"`
	SessionVersion uint64    `gorm:"column:session_version"`
	CreatedAt      time.Time `gorm:"column:created_at;autoCreateTime"`
	UpdatedAt      time.Time `gorm:"column:updated_at;autoCreateTime;autoUpdateTime"`
}

// New 创建账户 Store。连接池由调用方管理。
func New(db *gorm.DB) *Store {
	return &Store{db: db}
}

// Transaction 在同一 MySQL 事务中执行账户操作。
func (s *Store) Transaction(ctx context.Context, run func(*Store) error) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		return run(New(tx))
	})
}

// TableName 返回 Account 使用的数据库表名。
func (Account) TableName() string {
	return "accounts"
}

// CreateAccount 创建账户。
func (s *Store) CreateAccount(ctx context.Context, account Account) error {
	return s.db.WithContext(ctx).Create(&account).Error
}

// GetAccount 按主键读取账户。
func (s *Store) GetAccount(ctx context.Context, id uint64) (Account, error) {
	var account Account
	if err := s.db.WithContext(ctx).First(&account, "id = ?", id).Error; err != nil {
		return Account{}, accountReadError(err)
	}

	return account, nil
}

// GetAccountByUsername 按登录名读取账户。
func (s *Store) GetAccountByUsername(ctx context.Context, username string) (Account, error) {
	var account Account
	if err := s.db.WithContext(ctx).Where("username = ?", username).First(&account).Error; err != nil {
		return Account{}, accountReadError(err)
	}

	return account, nil
}

// SessionVersionForUpdate 读取并锁定账户版本，供事务内填充 Redis 缓存。
func (s *Store) SessionVersionForUpdate(ctx context.Context, id uint64) (uint64, error) {
	var account Account
	err := s.db.WithContext(ctx).Select("session_version").
		Clauses(clause.Locking{Strength: "UPDATE"}).Take(&account, "id = ?", id).Error
	if err != nil {
		return 0, accountReadError(err)
	}

	return account.SessionVersion, nil
}

// UpdatePassword 原子更新密码哈希和会话版本；密码已变化时不更新。
func (s *Store) UpdatePassword(ctx context.Context, id uint64, oldHash, newHash string) (bool, error) {
	result := s.db.WithContext(ctx).
		Model(&Account{}).
		Where("id = ? AND password_hash = ?", id, oldHash).
		Updates(map[string]any{
			"password_hash":   newHash,
			"session_version": gorm.Expr("session_version + 1"),
		})
	if result.Error != nil {
		return false, result.Error
	}

	return result.RowsAffected == 1, nil
}

func accountReadError(err error) error {
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return fmt.Errorf("%w: %w", ErrNotFound, err)
	}

	return err
}
