package opsstore

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// Account 表示控制台管理员账户记录。
type Account struct {
	ID             int64
	Username       string
	PasswordHash   string
	SessionVersion int64
	CreatedAt      time.Time
	UpdatedAt      time.Time
}

// Session 表示持久化在 PostgreSQL 中的管理员会话记录。
type Session struct {
	TokenHash      string
	AccountID      int64
	Username       string
	SessionVersion int64
	ExpiresAt      time.Time
	CreatedAt      time.Time
}

// CountAccounts 返回管理员账户总数。
func (s *Store) CountAccounts(ctx context.Context) (int64, error) {
	var total int64
	if err := s.pool.QueryRow(ctx, `SELECT count(*) FROM accounts`).Scan(&total); err != nil {
		return 0, fmt.Errorf("count accounts: %w", err)
	}

	return total, nil
}

// CreateAccount 创建管理员账户。
func (s *Store) CreateAccount(ctx context.Context, username, passwordHash string) (Account, error) {
	var acc Account
	err := s.pool.QueryRow(ctx, `
		INSERT INTO accounts (username, password_hash)
		VALUES ($1, $2)
		RETURNING id, username, password_hash, session_version, created_at, updated_at
	`, username, passwordHash).Scan(
		&acc.ID, &acc.Username, &acc.PasswordHash, &acc.SessionVersion, &acc.CreatedAt, &acc.UpdatedAt,
	)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == pgUniqueViolation {
			return Account{}, fmt.Errorf("%w: %w", ErrAlreadyExists, err)
		}

		return Account{}, fmt.Errorf("create account: %w", err)
	}

	return acc, nil
}

// GetAccountByUsername 按用户名读取管理员账户。
func (s *Store) GetAccountByUsername(ctx context.Context, username string) (Account, error) {
	var acc Account
	err := s.pool.QueryRow(ctx, `
		SELECT id, username, password_hash, session_version, created_at, updated_at
		FROM accounts WHERE username = $1
	`, username).Scan(
		&acc.ID, &acc.Username, &acc.PasswordHash, &acc.SessionVersion, &acc.CreatedAt, &acc.UpdatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return Account{}, ErrNotFound
	}

	if err != nil {
		return Account{}, fmt.Errorf("get account by username: %w", err)
	}

	return acc, nil
}

// GetAccountByID 按主键读取管理员账户。
func (s *Store) GetAccountByID(ctx context.Context, id int64) (Account, error) {
	var acc Account
	err := s.pool.QueryRow(ctx, `
		SELECT id, username, password_hash, session_version, created_at, updated_at
		FROM accounts WHERE id = $1
	`, id).Scan(
		&acc.ID, &acc.Username, &acc.PasswordHash, &acc.SessionVersion, &acc.CreatedAt, &acc.UpdatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return Account{}, ErrNotFound
	}

	if err != nil {
		return Account{}, fmt.Errorf("get account by id: %w", err)
	}

	return acc, nil
}

// UpdatePassword 更新账户密码哈希并递增 session_version 使旧会话全部失效。
func (s *Store) UpdatePassword(ctx context.Context, id int64, passwordHash string) (Account, error) {
	var acc Account
	err := s.pool.QueryRow(ctx, `
		UPDATE accounts
		SET password_hash = $2, session_version = session_version + 1, updated_at = now()
		WHERE id = $1
		RETURNING id, username, password_hash, session_version, created_at, updated_at
	`, id, passwordHash).Scan(
		&acc.ID, &acc.Username, &acc.PasswordHash, &acc.SessionVersion, &acc.CreatedAt, &acc.UpdatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return Account{}, ErrNotFound
	}

	if err != nil {
		return Account{}, fmt.Errorf("update account password: %w", err)
	}

	return acc, nil
}

// CreateSession 写入一条管理员会话记录。
func (s *Store) CreateSession(ctx context.Context, session Session) error {
	_, err := s.pool.Exec(ctx, `
		INSERT INTO admin_sessions (token_hash, account_id, username, session_version, expires_at)
		VALUES ($1, $2, $3, $4, $5)
	`, session.TokenHash, session.AccountID, session.Username, session.SessionVersion, session.ExpiresAt)
	if err != nil {
		return fmt.Errorf("create admin session: %w", err)
	}

	return nil
}

// GetSession 读取尚未过期的管理员会话。
func (s *Store) GetSession(ctx context.Context, tokenHash string) (Session, error) {
	var session Session
	err := s.pool.QueryRow(ctx, `
		SELECT token_hash, account_id, username, session_version, expires_at, created_at
		FROM admin_sessions
		WHERE token_hash = $1 AND expires_at > now()
	`, tokenHash).Scan(
		&session.TokenHash, &session.AccountID, &session.Username,
		&session.SessionVersion, &session.ExpiresAt, &session.CreatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return Session{}, ErrNotFound
	}

	if err != nil {
		return Session{}, fmt.Errorf("get admin session: %w", err)
	}

	return session, nil
}

// DeleteSession 删除指定会话。
func (s *Store) DeleteSession(ctx context.Context, tokenHash string) error {
	if _, err := s.pool.Exec(ctx, `DELETE FROM admin_sessions WHERE token_hash = $1`, tokenHash); err != nil {
		return fmt.Errorf("delete admin session: %w", err)
	}

	return nil
}
