// Package ratelimittest 提供跨 ratelimit.Limiter 实现复用的契约测试套件。
package ratelimittest

import (
	"testing"
	"time"

	"github.com/lgc202/ingate/internal/pkg/ratelimit"
)

// Run 对任意 Limiter 实现执行统一的限流、两阶段预扣、幂等结算与窗口重置契约测试。
func Run(t *testing.T, limiter ratelimit.Limiter, advance func(time.Duration)) {
	t.Helper()

	t.Run("enforces request rate limit and resets next window", func(t *testing.T) {
		req := ratelimit.CheckRequest{
			Subject: "ns:route:api-1",
			Rules:   []ratelimit.Rule{{Name: "rps", Window: ratelimit.WindowSecond, Limit: 2}},
			Hits:    1,
		}

		for i := range 2 {
			dec, err := limiter.Allow(t.Context(), req)
			if err != nil || !dec.Allowed {
				t.Fatalf("attempt %d Allow() = (%+v, %v), want allowed", i+1, dec, err)
			}
		}

		denied, err := limiter.Allow(t.Context(), req)
		if err != nil {
			t.Fatalf("3rd Allow() error = %v", err)
		}

		if denied.Allowed || denied.FailedRule != "rps" || denied.RetryAfter <= 0 {
			t.Errorf("3rd Allow() = %+v, want denied by rps with positive retryAfter", denied)
		}

		advance(2 * time.Second)

		afterReset, err := limiter.Allow(t.Context(), req)
		if err != nil || !afterReset.Allowed {
			t.Errorf("Allow() after window reset = (%+v, %v), want allowed", afterReset, err)
		}
	})

	t.Run("two-phase token reserve prevents overshoot and reconciles idempotently", func(t *testing.T) {
		tokenRules := []ratelimit.Rule{{Name: "tpm", Window: ratelimit.WindowMinute, Limit: 1000}}

		first, err := limiter.Allow(t.Context(), ratelimit.CheckRequest{
			Subject:      "ns:consumer:alice",
			TokenRules:   tokenRules,
			TokenReserve: 700,
			LeaseID:      "evt-1",
			LeaseTTL:     2 * time.Minute,
		})
		if err != nil || !first.Allowed || first.Remaining != 300 {
			t.Fatalf("first Allow() = (%+v, %v), want allowed with remaining=300", first, err)
		}

		second, err := limiter.Allow(t.Context(), ratelimit.CheckRequest{
			Subject:      "ns:consumer:alice",
			TokenRules:   tokenRules,
			TokenReserve: 500,
			LeaseID:      "evt-2",
			LeaseTTL:     2 * time.Minute,
		})
		if err != nil || second.Allowed || second.FailedRule != "tpm" {
			t.Fatalf("second Allow() = (%+v, %v), want denied by tpm", second, err)
		}

		reconcileReq := ratelimit.ReconcileRequest{
			Subject:        "ns:consumer:alice",
			EventID:        "evt-1",
			AdmittedAt:     first.AdmittedAt,
			TokenRules:     tokenRules,
			ActualTokens:   200,
			ReservedTokens: 700,
		}
		for range 2 {
			if err := limiter.Reconcile(t.Context(), reconcileReq); err != nil {
				t.Fatalf("Reconcile() error = %v", err)
			}
		}

		third, err := limiter.Allow(t.Context(), ratelimit.CheckRequest{
			Subject:      "ns:consumer:alice",
			TokenRules:   tokenRules,
			TokenReserve: 750,
			LeaseID:      "evt-3",
			LeaseTTL:     2 * time.Minute,
		})
		if err != nil || !third.Allowed || third.Remaining != 50 {
			t.Fatalf("third Allow() after refund = (%+v, %v), want allowed with remaining=50", third, err)
		}
	})

	t.Run("rejects invalid requests", func(t *testing.T) {
		if _, err := limiter.Allow(t.Context(), ratelimit.CheckRequest{}); err == nil {
			t.Error("Allow(empty) error = nil, want validation error")
		}

		if err := limiter.Reconcile(t.Context(), ratelimit.ReconcileRequest{Subject: "s"}); err == nil {
			t.Error("Reconcile(missing eventID) error = nil, want validation error")
		}
	})
}
