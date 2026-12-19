package redis_test

import (
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	goredis "github.com/redis/go-redis/v9"

	"github.com/lgc202/ingate/internal/pkg/ratelimit/ratelimittest"
	rlredis "github.com/lgc202/ingate/internal/pkg/ratelimit/redis"
)

func TestRedisLimiterContract(t *testing.T) {
	mini := miniredis.RunT(t)
	client := goredis.NewClient(&goredis.Options{Addr: mini.Addr()})
	t.Cleanup(func() {
		if err := client.Close(); err != nil {
			t.Error(err)
		}
	})

	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	mini.SetTime(now)

	limiter := rlredis.NewWithClock(client, func() time.Time { return now })

	ratelimittest.Run(t, limiter, func(d time.Duration) {
		now = now.Add(d)
		mini.FastForward(d)
	})
}
