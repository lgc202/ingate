// Package mysql 保存 Admin API 的管理员账户。
package mysql

import (
	"context"

	"gorm.io/gorm"
)

// Store 使用注入的 GORM 客户端访问管理员账户。
type Store struct {
	db *gorm.DB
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
