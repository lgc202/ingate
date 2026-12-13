package store

import (
	"errors"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/alicebob/miniredis/v2"
	gormmysql "gorm.io/driver/mysql"
	"gorm.io/gorm"

	"github.com/lgc202/ingate/internal/adminapi/errno"
	"github.com/lgc202/ingate/internal/adminapi/types"
	pkgconf "github.com/lgc202/ingate/internal/pkg/conf"
	redisclient "github.com/lgc202/ingate/internal/pkg/redis"
)

func TestAccountCreateTranslatesDuplicateKey(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("sqlmock.New() error = %v, want nil", err)
	}

	t.Cleanup(func() {
		mock.ExpectClose()
		if err := db.Close(); err != nil {
			t.Errorf("Close() error = %v, want nil", err)
		}

		if err := mock.ExpectationsWereMet(); err != nil {
			t.Errorf("SQL expectations error = %v, want nil", err)
		}
	})

	gormDB, err := gorm.Open(gormmysql.New(gormmysql.Config{
		Conn:                      db,
		SkipInitializeWithVersion: true,
	}), &gorm.Config{SkipDefaultTransaction: true})
	if err != nil {
		t.Fatalf("gorm.Open() error = %v, want nil", err)
	}

	accounts := NewAccounts(gormDB, nil)
	mock.ExpectExec("INSERT INTO `accounts`").WillReturnError(gorm.ErrDuplicatedKey)

	err = accounts.Create(t.Context(), types.Account{ID: 1, Username: "admin", PasswordHash: "hash", SessionVersion: 1})
	if !errors.Is(err, errno.ErrAlreadyExists) {
		t.Errorf("Create(duplicate) error = %v, want errno.ErrAlreadyExists", err)
	}
}

func TestAccountUpdatePasswordChangesHashAndSessionVersionTogether(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("sqlmock.New() error = %v, want nil", err)
	}

	t.Cleanup(func() {
		mock.ExpectClose()
		if err := db.Close(); err != nil {
			t.Errorf("Close() error = %v, want nil", err)
		}

		if err := mock.ExpectationsWereMet(); err != nil {
			t.Errorf("SQL expectations error = %v, want nil", err)
		}
	})

	gormDB, err := gorm.Open(gormmysql.New(gormmysql.Config{
		Conn:                      db,
		SkipInitializeWithVersion: true,
	}), &gorm.Config{})
	if err != nil {
		t.Fatalf("gorm.Open() error = %v, want nil", err)
	}

	redisServer := miniredis.RunT(t)
	client, err := redisclient.New(&pkgconf.Redis{Addrs: []string{redisServer.Addr()}})
	if err != nil {
		t.Fatalf("redisclient.New() error = %v, want nil", err)
	}

	t.Cleanup(func() { _ = client.Close() })

	accounts := NewAccounts(gormDB, NewSessions(client))
	query := "UPDATE `accounts` SET .*`session_version`=session_version \\+ 1.* WHERE id = \\? AND password_hash = \\?"

	mock.ExpectBegin()
	mock.ExpectExec(query).WithArgs("new-hash", sqlmock.AnyArg(), 1, "old-hash").WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()
	if err := accounts.UpdatePassword(t.Context(), 1, "old-hash", "new-hash"); err != nil {
		t.Errorf("UpdatePassword() error = %v, want nil", err)
	}

	mock.ExpectBegin()
	mock.ExpectExec(query).WithArgs("new-hash", sqlmock.AnyArg(), 1, "old-hash").WillReturnResult(sqlmock.NewResult(0, 0))
	mock.ExpectRollback()
	if err := accounts.UpdatePassword(t.Context(), 1, "old-hash", "new-hash"); !errors.Is(err, errno.ErrConflict) {
		t.Errorf("UpdatePassword(conflict) error = %v, want errno.ErrConflict", err)
	}
}
