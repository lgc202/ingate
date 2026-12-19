package service

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/lgc202/ingate/internal/controlplane/store/opsstore"
	"github.com/lgc202/ingate/internal/pkg/errorsx"
)

const (
	initialAdminUsername = "admin"
	initialAdminPassword = "admin"
	sessionDuration      = 24 * time.Hour
	sessionTokenSize     = 32
	initialPasswordEnv   = "INGATE_INITIAL_ADMIN_PASSWORD"
	dummyPasswordHash    = "$2a$10$N9qo8uLOickgx2ZMRZoMyeIjZAgcfl7p92ldGxad68LJZdL17lhWy"
)

// LoginResult 保存新建的登录态及其关联账户。
type LoginResult struct {
	Token      string
	ExpireTime time.Time
	Account    AccountInfo
}

// AuthenticatedSession 保存已验证请求的会话身份。
type AuthenticatedSession struct {
	ID        string
	AccountID uint64
}

// Account 实现基于 PostgreSQL opsstore 的管理员账户初始化、登录、会话认证与改密用例。
type Account struct {
	ops *opsstore.Store
}

// NewAccount 创建管理员账户服务。
func NewAccount(ops *opsstore.Store) *Account {
	return &Account{ops: ops}
}

// Bootstrap 在首次启动时创建默认管理员账户；并发启动时幂等处理唯一键冲突。
func (s *Account) Bootstrap(ctx context.Context) error {
	if s.ops == nil {
		return nil
	}

	count, err := s.ops.CountAccounts(ctx)
	if err != nil {
		return fmt.Errorf("count admin accounts: %w", err)
	}

	if count > 0 {
		return nil
	}

	password, configured := os.LookupEnv(initialPasswordEnv)
	if !configured {
		password = initialAdminPassword
	}

	if password == "" {
		return fmt.Errorf("%s must not be empty", initialPasswordEnv)
	}

	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return fmt.Errorf("hash initial admin password: %w", err)
	}

	if _, err := s.ops.CreateAccount(ctx, initialAdminUsername, string(hash)); err != nil && !errors.Is(err, opsstore.ErrAlreadyExists) {
		return fmt.Errorf("create initial admin: %w", err)
	}

	return nil
}

// Login 校验管理员密码并创建 24 小时有效的 PG 持久化 Bearer Session。
func (s *Account) Login(ctx context.Context, username, password string) (LoginResult, error) {
	if s.ops == nil {
		return LoginResult{}, ErrAuthUnavailable
	}

	account, err := s.ops.GetAccountByUsername(ctx, username)
	if err != nil {
		if errors.Is(err, opsstore.ErrNotFound) {
			_ = verifyPassword(dummyPasswordHash, password)

			return LoginResult{}, ErrAuthInvalidCredentials.WithCause(err)
		}

		return LoginResult{}, authUnavailableError(fmt.Errorf("read account: %w", err))
	}

	if err := verifyPassword(account.PasswordHash, password); err != nil {
		if errors.Is(err, ErrAuthInvalidCredentials) {
			return LoginResult{}, err
		}

		return LoginResult{}, authUnavailableError(fmt.Errorf("compare password: %w", err))
	}

	randomBytes := make([]byte, sessionTokenSize)
	if _, err := rand.Read(randomBytes); err != nil {
		return LoginResult{}, errorsx.FromError(fmt.Errorf("generate session token: %w", err))
	}

	token := base64.RawURLEncoding.EncodeToString(randomBytes)
	expireTime := time.Now().UTC().Add(sessionDuration)
	if err := s.ops.CreateSession(ctx, opsstore.Session{
		TokenHash:      sessionID(token),
		AccountID:      account.ID,
		Username:       account.Username,
		SessionVersion: account.SessionVersion,
		ExpiresAt:      expireTime,
	}); err != nil {
		return LoginResult{}, authUnavailableError(fmt.Errorf("create session: %w", err))
	}

	return LoginResult{
		Token:      token,
		ExpireTime: expireTime,
		Account:    toAccountType(account),
	}, nil
}

// Authenticate 校验 Bearer Token 与账户当前的会话版本。
func (s *Account) Authenticate(ctx context.Context, token string) (AuthenticatedSession, error) {
	if s.ops == nil {
		return AuthenticatedSession{}, ErrAuthUnavailable
	}

	decoded, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil || len(decoded) != sessionTokenSize {
		return AuthenticatedSession{}, ErrAuthSessionRequired
	}

	id := sessionID(token)
	session, err := s.ops.GetSession(ctx, id)
	if err != nil {
		if errors.Is(err, opsstore.ErrNotFound) {
			return AuthenticatedSession{}, ErrAuthSessionRequired.WithCause(err)
		}

		return AuthenticatedSession{}, authUnavailableError(fmt.Errorf("read session: %w", err))
	}

	account, err := s.ops.GetAccountByID(ctx, session.AccountID)
	if err != nil {
		if errors.Is(err, opsstore.ErrNotFound) {
			return AuthenticatedSession{}, ErrAuthSessionRequired.WithCause(err)
		}

		return AuthenticatedSession{}, authUnavailableError(fmt.Errorf("read account: %w", err))
	}

	if account.SessionVersion != session.SessionVersion {
		return AuthenticatedSession{}, ErrAuthSessionRequired
	}

	return AuthenticatedSession{ID: id, AccountID: uint64(account.ID)}, nil
}

// Logout 撤销当前登录态。
func (s *Account) Logout(ctx context.Context, id string) error {
	if s.ops == nil {
		return ErrAuthUnavailable
	}

	if err := s.ops.DeleteSession(ctx, id); err != nil {
		return authUnavailableError(fmt.Errorf("delete session: %w", err))
	}

	return nil
}

// Get 读取当前管理员账户。
func (s *Account) Get(ctx context.Context, accountID uint64) (AccountInfo, error) {
	if s.ops == nil {
		return AccountInfo{}, ErrAuthUnavailable
	}

	account, err := s.ops.GetAccountByID(ctx, int64(accountID))
	if err != nil {
		if errors.Is(err, opsstore.ErrNotFound) {
			return AccountInfo{}, ErrAuthSessionRequired.WithCause(err)
		}

		return AccountInfo{}, authUnavailableError(fmt.Errorf("read account: %w", err))
	}

	return toAccountType(account), nil
}

// ChangePassword 校验当前密码并自增会话版本以撤销全部旧登录态。
func (s *Account) ChangePassword(ctx context.Context, accountID uint64, currentPassword, newPassword string) error {
	account, err := s.Get(ctx, accountID)
	if err != nil {
		return err
	}

	if err := verifyPassword(account.PasswordHash, currentPassword); err != nil {
		if errors.Is(err, ErrAuthInvalidCredentials) {
			return ErrCurrentPasswordInvalid.WithCause(err)
		}

		return authUnavailableError(fmt.Errorf("compare current password: %w", err))
	}

	if currentPassword == newPassword {
		return ErrPasswordUnchanged
	}

	hash, err := bcrypt.GenerateFromPassword([]byte(newPassword), bcrypt.DefaultCost)
	if err != nil {
		return errorsx.FromError(fmt.Errorf("hash new password: %w", err))
	}

	if _, err := s.ops.UpdatePassword(ctx, int64(accountID), string(hash)); err != nil {
		return authUnavailableError(fmt.Errorf("update password: %w", err))
	}

	return nil
}

func toAccountType(a opsstore.Account) AccountInfo {
	return AccountInfo{
		ID:             uint64(a.ID),
		Username:       a.Username,
		PasswordHash:   a.PasswordHash,
		SessionVersion: uint64(a.SessionVersion),
	}
}

func authUnavailableError(err error) error {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return errorsx.FromError(err)
	}

	return ErrAuthUnavailable.WithCause(err)
}

func verifyPassword(hash, password string) error {
	err := bcrypt.CompareHashAndPassword([]byte(hash), []byte(password))
	if errors.Is(err, bcrypt.ErrMismatchedHashAndPassword) || errors.Is(err, bcrypt.ErrPasswordTooLong) {
		return ErrAuthInvalidCredentials.WithCause(err)
	}

	return err
}

func sessionID(token string) string {
	digest := sha256.Sum256([]byte(token))

	return hex.EncodeToString(digest[:])
}
