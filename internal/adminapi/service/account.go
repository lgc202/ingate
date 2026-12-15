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

	"github.com/lgc202/ingate/internal/adminapi/errno"
	"github.com/lgc202/ingate/internal/adminapi/types"
)

const (
	initialAdminID       = 1
	initialAdminUsername = "admin"
	initialAdminPassword = "admin"
	sessionDuration      = 24 * time.Hour
	sessionTokenSize     = 32
	initialPasswordEnv   = "INGATE_INITIAL_ADMIN_PASSWORD"
	// dummyPasswordHash 使用默认成本，使不存在的账户也执行一次 bcrypt。
	dummyPasswordHash = "$2a$10$N9qo8uLOickgx2ZMRZoMyeIjZAgcfl7p92ldGxad68LJZdL17lhWy"
)

var (
	// ErrInvalidCredentials 表示账户不存在或密码不匹配。
	ErrInvalidCredentials = errors.New("invalid credentials")
	// ErrSessionRequired 表示登录态不存在、过期或已被密码修改撤销。
	ErrSessionRequired = errors.New("session required")
	// ErrAuthUnavailable 表示认证依赖暂时不可用。
	ErrAuthUnavailable = errors.New("authentication unavailable")
	// ErrPasswordUnchanged 表示新旧密码相同。
	ErrPasswordUnchanged = errors.New("new password is unchanged")
)

// LoginResult 保存新建的登录态及其关联账户。
type LoginResult struct {
	Token      string
	ExpireTime time.Time
	Account    types.Account
}

// AuthenticatedSession 保存已验证请求的会话身份。
type AuthenticatedSession struct {
	ID        string
	AccountID uint64
}

// Account 实现管理员账户初始化、登录、认证与改密用例。
type Account struct {
	accounts accountStore
	sessions sessionStore
}

type accountStore interface {
	Create(context.Context, types.Account) error
	Get(context.Context, uint64) (types.Account, error)
	GetByUsername(context.Context, string) (types.Account, error)
	SessionVersion(context.Context, uint64) (uint64, error)
	UpdatePassword(context.Context, uint64, string, string) error
}

type sessionStore interface {
	Create(context.Context, string, types.Session, time.Time) error
	Get(context.Context, string) (types.Session, error)
	Delete(context.Context, string) error
}

// NewAccount 创建管理员账户服务。
func NewAccount(accounts accountStore, sessions sessionStore) *Account {
	return &Account{accounts: accounts, sessions: sessions}
}

// Bootstrap 在首次启动时创建默认管理员；并发启动时只有一个实例能够插入账户。
func (s *Account) Bootstrap(ctx context.Context) error {
	_, err := s.accounts.Get(ctx, initialAdminID)
	if err == nil {
		return nil
	}

	if !errors.Is(err, errno.ErrNotFound) {
		return fmt.Errorf("read initial admin: %w", err)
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

	account := types.Account{
		ID:             initialAdminID,
		Username:       initialAdminUsername,
		PasswordHash:   string(hash),
		SessionVersion: 1,
	}
	if err := s.accounts.Create(ctx, account); err != nil {
		if !errors.Is(err, errno.ErrAlreadyExists) {
			return fmt.Errorf("create initial admin: %w", err)
		}

		// 另一个实例可能刚完成创建；确认冲突来自已存在的初始账户 ID。
		if _, err := s.accounts.Get(ctx, initialAdminID); err != nil {
			return fmt.Errorf("read initial admin after conflict: %w", err)
		}
	}

	return nil
}

// Login 校验管理员密码并创建 24 小时有效的 Bearer Session。
func (s *Account) Login(ctx context.Context, username, password string) (LoginResult, error) {
	account, err := s.accounts.GetByUsername(ctx, username)
	if err != nil {
		if errors.Is(err, errno.ErrNotFound) {
			_ = verifyPassword(dummyPasswordHash, password)

			return LoginResult{}, mapAccountError(fmt.Errorf("%w: %w", ErrInvalidCredentials, err))
		}

		return LoginResult{}, mapAccountError(fmt.Errorf("%w: read account: %w", ErrAuthUnavailable, err))
	}

	if err := verifyPassword(account.PasswordHash, password); err != nil {
		if errors.Is(err, ErrInvalidCredentials) {
			return LoginResult{}, mapAccountError(err)
		}

		return LoginResult{}, mapAccountError(fmt.Errorf("%w: compare password: %w", ErrAuthUnavailable, err))
	}

	randomBytes := make([]byte, sessionTokenSize)
	if _, err := rand.Read(randomBytes); err != nil {
		return LoginResult{}, mapAccountError(fmt.Errorf("generate session token: %w", err))
	}

	token := base64.RawURLEncoding.EncodeToString(randomBytes)
	expireTime := time.Now().UTC().Add(sessionDuration)
	if err := s.sessions.Create(ctx, sessionID(token), types.Session{
		AccountID:      account.ID,
		AccountVersion: account.SessionVersion,
	}, expireTime); err != nil {
		return LoginResult{}, mapAccountError(fmt.Errorf("%w: create session: %w", ErrAuthUnavailable, err))
	}

	return LoginResult{Token: token, ExpireTime: expireTime, Account: account}, nil
}

// Authenticate 校验 Bearer Token 和账户当前的会话版本。
func (s *Account) Authenticate(ctx context.Context, token string) (AuthenticatedSession, error) {
	decoded, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil || len(decoded) != sessionTokenSize {
		return AuthenticatedSession{}, mapAccountError(ErrSessionRequired)
	}

	id := sessionID(token)
	session, err := s.sessions.Get(ctx, id)
	if err != nil {
		if errors.Is(err, errno.ErrNotFound) {
			return AuthenticatedSession{}, mapAccountError(fmt.Errorf("%w: %w", ErrSessionRequired, err))
		}

		return AuthenticatedSession{}, mapAccountError(fmt.Errorf("%w: read session: %w", ErrAuthUnavailable, err))
	}

	version, err := s.accounts.SessionVersion(ctx, session.AccountID)
	if err != nil {
		if errors.Is(err, errno.ErrNotFound) {
			return AuthenticatedSession{}, mapAccountError(fmt.Errorf("%w: %w", ErrSessionRequired, err))
		}

		return AuthenticatedSession{}, mapAccountError(fmt.Errorf("%w: read account session version: %w", ErrAuthUnavailable, err))
	}

	if version != session.AccountVersion {
		return AuthenticatedSession{}, mapAccountError(ErrSessionRequired)
	}

	return AuthenticatedSession{ID: id, AccountID: session.AccountID}, nil
}

// Logout 撤销当前登录态。
func (s *Account) Logout(ctx context.Context, id string) error {
	if err := s.sessions.Delete(ctx, id); err != nil {
		return mapAccountError(fmt.Errorf("%w: delete session: %w", ErrAuthUnavailable, err))
	}

	return nil
}

// Get 读取当前管理员账户。
func (s *Account) Get(ctx context.Context, accountID uint64) (types.Account, error) {
	account, err := s.accounts.Get(ctx, accountID)
	if err != nil {
		if errors.Is(err, errno.ErrNotFound) {
			return types.Account{}, mapAccountError(fmt.Errorf("%w: %w", ErrSessionRequired, err))
		}

		return types.Account{}, mapAccountError(fmt.Errorf("%w: read account: %w", ErrAuthUnavailable, err))
	}

	return account, nil
}

// ChangePassword 校验当前密码并撤销账户的全部旧登录态。
func (s *Account) ChangePassword(ctx context.Context, accountID uint64, currentPassword, newPassword string) error {
	account, err := s.Get(ctx, accountID)
	if err != nil {
		return err
	}

	if err := verifyPassword(account.PasswordHash, currentPassword); err != nil {
		if errors.Is(err, ErrInvalidCredentials) {
			return errno.CurrentPasswordInvalid.WithCause(err)
		}

		return mapAccountError(fmt.Errorf("%w: compare current password: %w", ErrAuthUnavailable, err))
	}

	if currentPassword == newPassword {
		return mapAccountError(ErrPasswordUnchanged)
	}

	hash, err := bcrypt.GenerateFromPassword([]byte(newPassword), bcrypt.DefaultCost)
	if err != nil {
		return mapAccountError(fmt.Errorf("hash new password: %w", err))
	}

	if err := s.accounts.UpdatePassword(ctx, accountID, account.PasswordHash, string(hash)); err != nil {
		if errors.Is(err, errno.ErrConflict) {
			return errno.CurrentPasswordInvalid.WithCause(fmt.Errorf("%w: %w", ErrInvalidCredentials, err))
		}

		return mapAccountError(fmt.Errorf("%w: update password: %w", ErrAuthUnavailable, err))
	}

	return nil
}

func mapAccountError(err error) error {
	if err == nil {
		return nil
	}

	switch {
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return errno.Fallback(err)
	case errors.Is(err, ErrInvalidCredentials):
		return errno.AuthInvalidCredentials.WithCause(err)
	case errors.Is(err, ErrPasswordUnchanged):
		return errno.PasswordUnchanged.WithCause(err)
	case errors.Is(err, ErrSessionRequired):
		return errno.AuthSessionRequired.WithCause(err)
	case errors.Is(err, ErrAuthUnavailable):
		return errno.AuthUnavailable.WithCause(err)
	default:
		return errno.Fallback(err)
	}
}

func verifyPassword(hash, password string) error {
	err := bcrypt.CompareHashAndPassword([]byte(hash), []byte(password))
	if errors.Is(err, bcrypt.ErrMismatchedHashAndPassword) || errors.Is(err, bcrypt.ErrPasswordTooLong) {
		return fmt.Errorf("%w: %w", ErrInvalidCredentials, err)
	}

	return err
}

func sessionID(token string) string {
	digest := sha256.Sum256([]byte(token))

	return hex.EncodeToString(digest[:])
}
