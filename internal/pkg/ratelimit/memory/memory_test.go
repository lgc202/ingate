package memory_test

import (
	"testing"
	"time"

	"github.com/lgc202/ingate/internal/pkg/ratelimit"
	"github.com/lgc202/ingate/internal/pkg/ratelimit/memory"
	"github.com/lgc202/ingate/internal/pkg/ratelimit/ratelimittest"
)

func TestMemoryLimiterContractAndLeaseExpiry(t *testing.T) {
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	mem := memory.NewWithClock(func() time.Time { return now })

	ratelimittest.Run(t, mem, func(d time.Duration) {
		now = now.Add(d)
	})

	t.Run("expired lease releases reserved tokens on crash", func(t *testing.T) {
		rules := []ratelimit.Rule{{Name: "tpd", Window: ratelimit.WindowDay, Limit: 100}}
		dec, err := mem.Allow(t.Context(), ratelimit.CheckRequest{
			Subject:      "ns:consumer:crash",
			TokenRules:   rules,
			TokenReserve: 90,
			LeaseID:      "crash-evt",
			LeaseTTL:     30 * time.Second,
		})
		if err != nil || !dec.Allowed {
			t.Fatalf("initial Allow() = (%+v, %v), want allowed", dec, err)
		}

		now = now.Add(31 * time.Second)

		afterExpiry, err := mem.Allow(t.Context(), ratelimit.CheckRequest{
			Subject:      "ns:consumer:crash",
			TokenRules:   rules,
			TokenReserve: 80,
			LeaseID:      "next-evt",
			LeaseTTL:     30 * time.Second,
		})
		if err != nil || !afterExpiry.Allowed {
			t.Fatalf("Allow() after lease expiry = (%+v, %v), want allowed", afterExpiry, err)
		}
	})
}
