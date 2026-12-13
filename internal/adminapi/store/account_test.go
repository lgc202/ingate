package store

import (
	"errors"
	"testing"

	"github.com/alicebob/miniredis/v2"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/pashagolub/pgxmock/v5"

	"github.com/lgc202/ingate/internal/adminapi/errno"
	"github.com/lgc202/ingate/internal/adminapi/types"
	pkgconf "github.com/lgc202/ingate/internal/pkg/conf"
	redisclient "github.com/lgc202/ingate/internal/pkg/redis"
)

func TestAccountCreateTranslatesDuplicateKey(t *testing.T) {
	mock, err := pgxmock.NewPool()
	if err != nil {
		t.Fatalf("pgxmock.NewPool() error = %v, want nil", err)
	}

	t.Cleanup(func() {
		mock.Close()
		if err := mock.ExpectationsWereMet(); err != nil {
			t.Errorf("SQL expectations error = %v, want nil", err)
		}
	})

	accounts := NewAccounts(mock, nil)
	mock.ExpectExec("INSERT INTO accounts").
		WithArgs(int64(1), "admin", "hash", int64(1)).
		WillReturnError(&pgconn.PgError{Code: pgUniqueViolation})

	err = accounts.Create(t.Context(), types.Account{ID: 1, Username: "admin", PasswordHash: "hash", SessionVersion: 1})
	if !errors.Is(err, errno.ErrAlreadyExists) {
		t.Errorf("Create(duplicate) error = %v, want errno.ErrAlreadyExists", err)
	}
}

func TestAccountUpdatePasswordChangesHashAndSessionVersionTogether(t *testing.T) {
	mock, err := pgxmock.NewPool()
	if err != nil {
		t.Fatalf("pgxmock.NewPool() error = %v, want nil", err)
	}

	t.Cleanup(func() {
		mock.Close()
		if err := mock.ExpectationsWereMet(); err != nil {
			t.Errorf("SQL expectations error = %v, want nil", err)
		}
	})

	redisServer := miniredis.RunT(t)
	client, err := redisclient.New(&pkgconf.Redis{Addrs: []string{redisServer.Addr()}})
	if err != nil {
		t.Fatalf("redisclient.New() error = %v, want nil", err)
	}

	t.Cleanup(func() { _ = client.Close() })

	accounts := NewAccounts(mock, NewSessions(client))
	const query = "UPDATE accounts"

	mock.ExpectBegin()
	mock.ExpectExec(query).WithArgs("new-hash", int64(1), "old-hash").WillReturnResult(pgxmock.NewResult("UPDATE", 1))
	mock.ExpectCommit()
	if err := accounts.UpdatePassword(t.Context(), 1, "old-hash", "new-hash"); err != nil {
		t.Errorf("UpdatePassword() error = %v, want nil", err)
	}

	mock.ExpectBegin()
	mock.ExpectExec(query).WithArgs("new-hash", int64(1), "old-hash").WillReturnResult(pgxmock.NewResult("UPDATE", 0))
	mock.ExpectRollback()
	if err := accounts.UpdatePassword(t.Context(), 1, "old-hash", "new-hash"); !errors.Is(err, errno.ErrConflict) {
		t.Errorf("UpdatePassword(conflict) error = %v, want errno.ErrConflict", err)
	}
}
