// Package account 实现管理员账户用例。
package account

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

	"github.com/lgc202/ingate/internal/adminapi/repository"
	"golang.org/x/crypto/bcrypt"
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
	// ErrUnavailable 表示认证依赖暂时不可用。
	ErrUnavailable = errors.New("authentication unavailable")
	// ErrPasswordUnchanged 表示新旧密码相同。
	ErrPasswordUnchanged = errors.New("new password is unchanged")
)

// Account 表示管理员账户及其认证状态。
type Account = repository.Account

// LoginResult 保存新建的登录态及其关联账户。
type LoginResult struct {
	Token      string
	ExpireTime time.Time
	Account    repository.Account
}

// AuthenticatedSession 保存已验证的登录态身份。
type AuthenticatedSession struct {
	ID        string
	AccountID uint64
}

// Service 实现管理员账户用例。
type Service struct {
	accounts accountRepository
	sessions sessionRepository
}

type accountRepository interface {
	Create(context.Context, repository.Account) error
	Get(context.Context, uint64) (repository.Account, error)
	GetByUsername(context.Context, string) (repository.Account, error)
	SessionVersion(context.Context, uint64) (uint64, error)
	UpdatePassword(context.Context, uint64, string, string) error
}

type sessionRepository interface {
	Create(context.Context, string, repository.Session, time.Time) error
	Get(context.Context, string) (repository.Session, error)
	Delete(context.Context, string) error
}

// New 创建管理员账户 Service。
func New(accounts accountRepository, sessions sessionRepository) *Service {
	return &Service{accounts: accounts, sessions: sessions}
}

// Bootstrap 在首次启动时创建默认管理员。
// 已存在的管理员不会被覆盖；并发启动时只有一个实例能够插入账户。
func (s *Service) Bootstrap(ctx context.Context) error {
	_, err := s.accounts.Get(ctx, initialAdminID)
	if err == nil {
		return nil
	}

	if !errors.Is(err, repository.ErrAccountNotFound) {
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

	account := repository.Account{
		ID:             initialAdminID,
		Username:       initialAdminUsername,
		PasswordHash:   string(hash),
		SessionVersion: 1,
	}
	if err := s.accounts.Create(ctx, account); err != nil {
		if !errors.Is(err, repository.ErrAccountAlreadyExists) {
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
func (s *Service) Login(ctx context.Context, username, password string) (LoginResult, error) {
	account, err := s.accounts.GetByUsername(ctx, username)
	if err != nil {
		if errors.Is(err, repository.ErrAccountNotFound) {
			_ = verifyPassword(dummyPasswordHash, password)

			return LoginResult{}, fmt.Errorf("%w: %w", ErrInvalidCredentials, err)
		}

		return LoginResult{}, fmt.Errorf("%w: read account: %w", ErrUnavailable, err)
	}

	if err := verifyPassword(account.PasswordHash, password); err != nil {
		if errors.Is(err, ErrInvalidCredentials) {
			return LoginResult{}, err
		}

		return LoginResult{}, fmt.Errorf("%w: compare password: %w", ErrUnavailable, err)
	}

	randomBytes := make([]byte, sessionTokenSize)
	if _, err := rand.Read(randomBytes); err != nil {
		return LoginResult{}, fmt.Errorf("generate session token: %w", err)
	}

	token := base64.RawURLEncoding.EncodeToString(randomBytes)
	expireTime := time.Now().UTC().Add(sessionDuration)
	if err := s.sessions.Create(ctx, sessionID(token), repository.Session{
		AccountID:      account.ID,
		AccountVersion: account.SessionVersion,
	}, expireTime); err != nil {
		return LoginResult{}, fmt.Errorf("%w: create session: %w", ErrUnavailable, err)
	}

	return LoginResult{Token: token, ExpireTime: expireTime, Account: account}, nil
}

// Authenticate 校验 Bearer Token 和账户当前的会话版本。
func (s *Service) Authenticate(ctx context.Context, token string) (AuthenticatedSession, error) {
	decoded, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil || len(decoded) != sessionTokenSize {
		return AuthenticatedSession{}, ErrSessionRequired
	}

	id := sessionID(token)
	session, err := s.sessions.Get(ctx, id)
	if err != nil {
		if errors.Is(err, repository.ErrSessionNotFound) {
			return AuthenticatedSession{}, fmt.Errorf("%w: %w", ErrSessionRequired, err)
		}

		return AuthenticatedSession{}, fmt.Errorf("%w: read session: %w", ErrUnavailable, err)
	}

	version, err := s.accounts.SessionVersion(ctx, session.AccountID)
	if err != nil {
		if errors.Is(err, repository.ErrAccountNotFound) {
			return AuthenticatedSession{}, fmt.Errorf("%w: %w", ErrSessionRequired, err)
		}

		return AuthenticatedSession{}, fmt.Errorf("%w: read account session version: %w", ErrUnavailable, err)
	}

	if version != session.AccountVersion {
		return AuthenticatedSession{}, ErrSessionRequired
	}

	return AuthenticatedSession{ID: id, AccountID: session.AccountID}, nil
}

// Logout 撤销当前登录态。
func (s *Service) Logout(ctx context.Context, sessionID string) error {
	if err := s.sessions.Delete(ctx, sessionID); err != nil {
		return fmt.Errorf("%w: delete session: %w", ErrUnavailable, err)
	}

	return nil
}

// Get 读取当前管理员账户。
func (s *Service) Get(ctx context.Context, accountID uint64) (repository.Account, error) {
	account, err := s.accounts.Get(ctx, accountID)
	if err != nil {
		if errors.Is(err, repository.ErrAccountNotFound) {
			return repository.Account{}, fmt.Errorf("%w: %w", ErrSessionRequired, err)
		}

		return repository.Account{}, fmt.Errorf("%w: read account: %w", ErrUnavailable, err)
	}

	return account, nil
}

// ChangePassword 校验当前密码并撤销账户的全部旧登录态。
func (s *Service) ChangePassword(ctx context.Context, accountID uint64, currentPassword, newPassword string) error {
	account, err := s.Get(ctx, accountID)
	if err != nil {
		return err
	}

	if err := verifyPassword(account.PasswordHash, currentPassword); err != nil {
		if errors.Is(err, ErrInvalidCredentials) {
			return err
		}

		return fmt.Errorf("%w: compare current password: %w", ErrUnavailable, err)
	}

	if currentPassword == newPassword {
		return ErrPasswordUnchanged
	}

	hash, err := bcrypt.GenerateFromPassword([]byte(newPassword), bcrypt.DefaultCost)
	if err != nil {
		return fmt.Errorf("hash new password: %w", err)
	}

	if err := s.accounts.UpdatePassword(ctx, accountID, account.PasswordHash, string(hash)); err != nil {
		if errors.Is(err, repository.ErrAccountChanged) {
			return fmt.Errorf("%w: %w", ErrInvalidCredentials, err)
		}

		return fmt.Errorf("%w: update password: %w", ErrUnavailable, err)
	}

	return nil
}

// verifyPassword 统一密码不匹配的错误分类，其他 bcrypt 错误由调用方补充用例上下文。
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
