package redis_test

import (
	"testing"

	"github.com/alicebob/miniredis/v2"
	goredis "github.com/redis/go-redis/v9"

	"github.com/lgc202/ingate/internal/pkg/notifier/notifiertest"
	notifierredis "github.com/lgc202/ingate/internal/pkg/notifier/redis"
)

func TestRedisNotifierContract(t *testing.T) {
	mini := miniredis.RunT(t)
	client := goredis.NewClient(&goredis.Options{Addr: mini.Addr()})
	t.Cleanup(func() {
		if err := client.Close(); err != nil {
			t.Error(err)
		}
	})

	notifiertest.Run(t, notifierredis.New(client, "ingate:test:changed", nil))
}
