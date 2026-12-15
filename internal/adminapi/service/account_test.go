package service

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/lgc202/ingate/internal/adminapi/errno"
	"github.com/lgc202/ingate/internal/adminapi/store"
	"github.com/lgc202/ingate/internal/adminapi/types"
)

type fakeAccountStore struct {
	account             types.Account
	updatePasswordCalls int
	updatePasswordErr   error
}

type fakeSessionStore struct {
	items       map[string]types.Session
	createCalls int
}

func TestAccountSessionLifecycle(t *testing.T) {
	ctx := t.Context()
	accounts := new(fakeAccountStore)
	sessions := &fakeSessionStore{items: make(map[string]types.Session)}
	svc := NewAccount(accounts, sessions)

	if err := svc.Bootstrap(ctx); err != nil {
		t.Fatalf("Bootstrap() error = %v, want nil", err)
	}

	login, err := svc.Login(ctx, "admin", "admin")
	if err != nil {
		t.Fatalf("Login(admin, admin) error = %v, want nil", err)
	}

	identity, err := svc.Authenticate(ctx, login.Token)
	if err != nil {
		t.Fatalf("Authenticate(initial token) error = %v, want nil", err)
	}

	if identity.AccountID != initialAdminID || identity.ID != sessionID(login.Token) {
		t.Errorf("Authenticate(initial token) = %+v, want account %d and hashed token ID", identity, initialAdminID)
	}

	if err := svc.ChangePassword(ctx, initialAdminID, "wrong", "new-password"); !errors.Is(err, errno.ErrCurrentPasswordInvalid) {
		t.Errorf("ChangePassword(wrong current password) error = %v, want ErrCurrentPasswordInvalid", err)
	}

	if _, err := svc.Authenticate(ctx, login.Token); err != nil {
		t.Errorf("Authenticate(initial token after failed change) error = %v, want nil", err)
	}

	if err := svc.ChangePassword(ctx, initialAdminID, "admin", "new-password"); err != nil {
		t.Fatalf("ChangePassword(admin, new-password) error = %v, want nil", err)
	}

	if _, err := svc.Authenticate(ctx, login.Token); !errors.Is(err, errno.ErrAuthSessionRequired) {
		t.Errorf("Authenticate(initial token after password change) error = %v, want ErrAuthSessionRequired", err)
	}

	if err := svc.Bootstrap(ctx); err != nil {
		t.Fatalf("Bootstrap(existing admin) error = %v, want nil", err)
	}

	if _, err := svc.Login(ctx, "admin", "admin"); !errors.Is(err, errno.ErrAuthInvalidCredentials) {
		t.Errorf("Login(admin, old password) error = %v, want ErrAuthInvalidCredentials", err)
	}

	login, err = svc.Login(ctx, "admin", "new-password")
	if err != nil {
		t.Fatalf("Login(admin, new-password) error = %v, want nil", err)
	}

	if _, err := svc.Authenticate(ctx, login.Token); err != nil {
		t.Fatalf("Authenticate(new token) error = %v, want nil", err)
	}

	if err := svc.Logout(ctx, sessionID(login.Token)); err != nil {
		t.Fatalf("Logout(new token) error = %v, want nil", err)
	}

	if _, err := svc.Authenticate(ctx, login.Token); !errors.Is(err, errno.ErrAuthSessionRequired) {
		t.Errorf("Authenticate(new token after logout) error = %v, want ErrAuthSessionRequired", err)
	}
}

func TestBootstrapUsesConfiguredInitialPassword(t *testing.T) {
	t.Setenv(initialPasswordEnv, "configured-test-password")
	accounts := new(fakeAccountStore)
	svc := NewAccount(accounts, nil)

	if err := svc.Bootstrap(t.Context()); err != nil {
		t.Fatalf("Bootstrap(configured password) error = %v, want nil", err)
	}

	if err := verifyPassword(accounts.account.PasswordHash, "configured-test-password"); err != nil {
		t.Errorf("configured password failed verification: %v", err)
	}

	if err := verifyPassword(accounts.account.PasswordHash, initialAdminPassword); !errors.Is(err, errno.ErrAuthInvalidCredentials) {
		t.Errorf("verify default password = %v, want ErrAuthInvalidCredentials", err)
	}

	t.Setenv(initialPasswordEnv, "")
	if err := svc.Bootstrap(t.Context()); err != nil {
		t.Errorf("Bootstrap(existing account) error = %v, want nil", err)
	}

	if err := NewAccount(new(fakeAccountStore), nil).Bootstrap(t.Context()); err == nil {
		t.Error("Bootstrap(explicit empty password) succeeded")
	}
}

func TestPasswordVerificationRejectsIncorrectPassword(t *testing.T) {
	hash := passwordHash(t, "current-password")
	operations := []struct {
		name string
		run  func(context.Context, *Account, string) error
	}{
		{
			name: "Login",
			run: func(ctx context.Context, svc *Account, password string) error {
				_, err := svc.Login(ctx, "admin", password)

				return err
			},
		},
		{
			name: "ChangePassword",
			run: func(ctx context.Context, svc *Account, password string) error {
				return svc.ChangePassword(ctx, initialAdminID, password, "new-password")
			},
		},
	}

	for _, operation := range operations {
		t.Run(operation.name, func(t *testing.T) {
			for _, password := range []string{"wrong-password", "", strings.Repeat("x", 73)} {
				t.Run("password="+password, func(t *testing.T) {
					account := types.Account{
						ID:             initialAdminID,
						Username:       "admin",
						PasswordHash:   hash,
						SessionVersion: 7,
					}
					accounts := &fakeAccountStore{account: account}
					sessions := &fakeSessionStore{items: make(map[string]types.Session)}
					svc := NewAccount(accounts, sessions)

					err := operation.run(t.Context(), svc, password)
					if !errors.Is(err, errno.ErrAuthInvalidCredentials) || !errors.Is(err, bcrypt.ErrMismatchedHashAndPassword) || errors.Is(err, errno.ErrAuthUnavailable) {
						t.Errorf("%s(password=%q) error = %v, want ErrAuthInvalidCredentials with bcrypt mismatch cause", operation.name, password, err)
					}

					if sessions.createCalls != 0 || len(sessions.items) != 0 || accounts.updatePasswordCalls != 0 || accounts.account != account {
						t.Errorf("%s(password=%q) mutated session/account state unexpectedly", operation.name, password)
					}
				})
			}
		})
	}
}

func TestPasswordVerificationRejectsMalformedHash(t *testing.T) {
	hash := passwordHash(t, "current-password")
	tests := []struct {
		name      string
		hash      string
		wantCause error
	}{
		{name: "short", hash: "broken", wantCause: bcrypt.ErrHashTooShort},
		{name: "prefix", hash: "!" + hash[1:], wantCause: bcrypt.InvalidHashPrefixError('!')},
		{name: "version", hash: "$3" + hash[2:], wantCause: bcrypt.HashVersionTooNewError('3')},
		{name: "cost", hash: hash[:4] + "03" + hash[6:], wantCause: bcrypt.InvalidCostError(3)},
	}
	operations := []struct {
		name        string
		run         func(context.Context, *Account) error
		wantContext string
	}{
		{
			name: "Login",
			run: func(ctx context.Context, svc *Account) error {
				_, err := svc.Login(ctx, "admin", "current-password")

				return err
			},
			wantContext: "compare password",
		},
		{
			name: "ChangePassword",
			run: func(ctx context.Context, svc *Account) error {
				return svc.ChangePassword(ctx, initialAdminID, "current-password", "new-password")
			},
			wantContext: "compare current password",
		},
	}

	for _, operation := range operations {
		t.Run(operation.name, func(t *testing.T) {
			for _, tt := range tests {
				t.Run(tt.name, func(t *testing.T) {
					account := types.Account{
						ID:             initialAdminID,
						Username:       "admin",
						PasswordHash:   tt.hash,
						SessionVersion: 7,
					}
					accounts := &fakeAccountStore{account: account}
					sessions := &fakeSessionStore{items: make(map[string]types.Session)}
					svc := NewAccount(accounts, sessions)

					err := operation.run(t.Context(), svc)
					if !errors.Is(err, errno.ErrAuthUnavailable) || errors.Is(err, errno.ErrAuthInvalidCredentials) || !errors.Is(err, tt.wantCause) || !strings.Contains(err.Error(), operation.wantContext) {
						t.Errorf("%s(hash=%q) error = %v, want ErrAuthUnavailable with %v and %q", operation.name, tt.hash, err, tt.wantCause, operation.wantContext)
					}
				})
			}
		})
	}
}

func TestMissingAuthenticationRecordsPreserveCause(t *testing.T) {
	token := base64.RawURLEncoding.EncodeToString(make([]byte, sessionTokenSize))
	tests := []struct {
		name      string
		run       func(context.Context, *Account) error
		wantErr   error
		wantCause error
	}{
		{
			name: "login account missing",
			run: func(ctx context.Context, svc *Account) error {
				_, err := svc.Login(ctx, "admin", "password")

				return err
			},
			wantErr:   errno.ErrAuthInvalidCredentials,
			wantCause: store.ErrNotFound,
		},
		{
			name: "authenticated account missing",
			run: func(ctx context.Context, svc *Account) error {
				_, err := svc.Authenticate(ctx, token)

				return err
			},
			wantErr:   errno.ErrAuthSessionRequired,
			wantCause: store.ErrNotFound,
		},
		{
			name: "session missing",
			run: func(ctx context.Context, svc *Account) error {
				otherToken := base64.RawURLEncoding.EncodeToString([]byte(strings.Repeat("x", sessionTokenSize)))
				_, err := svc.Authenticate(ctx, otherToken)

				return err
			},
			wantErr:   errno.ErrAuthSessionRequired,
			wantCause: store.ErrNotFound,
		},
		{
			name: "current account missing",
			run: func(ctx context.Context, svc *Account) error {
				_, err := svc.Get(ctx, initialAdminID)

				return err
			},
			wantErr:   errno.ErrAuthSessionRequired,
			wantCause: store.ErrNotFound,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			accounts := new(fakeAccountStore)
			sessions := &fakeSessionStore{items: map[string]types.Session{
				sessionID(token): {AccountID: initialAdminID, AccountVersion: 1},
			}}
			svc := NewAccount(accounts, sessions)

			err := tt.run(t.Context(), svc)
			if !errors.Is(err, tt.wantErr) || !errors.Is(err, tt.wantCause) {
				t.Errorf("%s error = %v, want %v and cause %v", tt.name, err, tt.wantErr, tt.wantCause)
			}
		})
	}
}

func TestChangePasswordPreservesConflictCause(t *testing.T) {
	cause := fmt.Errorf("concurrent password update: %w", store.ErrConflict)
	accounts := &fakeAccountStore{
		account: types.Account{
			ID:           initialAdminID,
			Username:     "admin",
			PasswordHash: passwordHash(t, "current-password"),
		},
		updatePasswordErr: cause,
	}
	svc := NewAccount(accounts, &fakeSessionStore{items: make(map[string]types.Session)})

	err := svc.ChangePassword(t.Context(), initialAdminID, "current-password", "new-password")
	if !errors.Is(err, errno.ErrCurrentPasswordInvalid) || !errors.Is(err, cause) {
		t.Errorf("ChangePassword(concurrent update) error = %v, want ErrCurrentPasswordInvalid and original cause", err)
	}
}

func (r *fakeAccountStore) Create(_ context.Context, account types.Account) error {
	if r.account.ID != 0 {
		return store.ErrAlreadyExists
	}

	r.account = account

	return nil
}

func (r *fakeAccountStore) Get(_ context.Context, id uint64) (types.Account, error) {
	if r.account.ID != id {
		return types.Account{}, store.ErrNotFound
	}

	return r.account, nil
}

func (r *fakeAccountStore) GetByUsername(_ context.Context, username string) (types.Account, error) {
	if r.account.Username != username {
		return types.Account{}, store.ErrNotFound
	}

	return r.account, nil
}

func (r *fakeAccountStore) SessionVersion(ctx context.Context, id uint64) (uint64, error) {
	account, err := r.Get(ctx, id)

	return account.SessionVersion, err
}

func (r *fakeAccountStore) UpdatePassword(_ context.Context, id uint64, oldHash, newHash string) error {
	r.updatePasswordCalls++
	if r.updatePasswordErr != nil {
		return r.updatePasswordErr
	}

	if r.account.ID != id || r.account.PasswordHash != oldHash {
		return store.ErrConflict
	}

	r.account.PasswordHash = newHash
	r.account.SessionVersion++

	return nil
}

func (r *fakeSessionStore) Create(_ context.Context, id string, session types.Session, _ time.Time) error {
	r.createCalls++
	r.items[id] = session

	return nil
}

func (r *fakeSessionStore) Get(_ context.Context, id string) (types.Session, error) {
	session, ok := r.items[id]
	if !ok {
		return types.Session{}, store.ErrNotFound
	}

	return session, nil
}

func (r *fakeSessionStore) Delete(_ context.Context, id string) error {
	delete(r.items, id)

	return nil
}

func passwordHash(t *testing.T, password string) string {
	t.Helper()
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.MinCost)
	if err != nil {
		t.Fatalf("GenerateFromPassword(test password, MinCost) error = %v, want nil", err)
	}

	return string(hash)
}
