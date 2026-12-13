package store

import (
	"errors"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	goredis "github.com/redis/go-redis/v9"

	"github.com/lgc202/ingate/internal/adminapi/errno"
	"github.com/lgc202/ingate/internal/adminapi/types"
	pkgconf "github.com/lgc202/ingate/internal/pkg/conf"
	redisclient "github.com/lgc202/ingate/internal/pkg/redis"
)

func TestSessionExpiresAndCanBeDeleted(t *testing.T) {
	server := miniredis.RunT(t)
	client, err := redisclient.New(&pkgconf.Redis{Addrs: []string{server.Addr()}})
	if err != nil {
		t.Fatalf("redisclient.New() error = %v, want nil", err)
	}

	t.Cleanup(func() {
		if err := client.Close(); err != nil {
			t.Errorf("Close() error = %v, want nil", err)
		}
	})

	sessions := NewSessions(client)
	want := types.Session{AccountID: 1, AccountVersion: 3}

	if err := sessions.Create(t.Context(), "first", want, time.Now().Add(time.Hour)); err != nil {
		t.Fatalf("Create(first) error = %v, want nil", err)
	}

	got, err := sessions.Get(t.Context(), "first")
	if err != nil || got != want {
		t.Fatalf("Get(first) = (%+v, %v), want (%+v, nil)", got, err, want)
	}

	if err := sessions.Delete(t.Context(), "first"); err != nil {
		t.Errorf("Delete(first) error = %v, want nil", err)
	}

	if _, err := sessions.Get(t.Context(), "first"); !errors.Is(err, errno.ErrNotFound) || !errors.Is(err, goredis.Nil) {
		t.Errorf("Get(first) after Delete error = %v, want errno.ErrNotFound and Redis nil cause", err)
	}

	if err := sessions.Create(t.Context(), "second", want, time.Now().Add(time.Hour)); err != nil {
		t.Fatalf("Create(second) error = %v, want nil", err)
	}

	server.FastForward(2 * time.Hour)
	if _, err := sessions.Get(t.Context(), "second"); !errors.Is(err, errno.ErrNotFound) || !errors.Is(err, goredis.Nil) {
		t.Errorf("Get(second) after expiry error = %v, want errno.ErrNotFound and Redis nil cause", err)
	}
}
