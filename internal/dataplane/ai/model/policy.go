package model

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/lgc202/ingate/internal/dataplane/ai/bridge"
	"github.com/lgc202/ingate/internal/dataplane/snapshot"
)

func (p *Proxy) checkRateLimit(
	ctx context.Context,
	rl snapshot.RateLimitContext,
	hasBudget bool,
	tokenReserve int64,
	leaseID string,
) (time.Time, int64, error) {
	if !rl.HasRules(true) && !hasBudget {
		return time.Time{}, 0, nil
	}

	if p.rateLimiter == nil {
		failClosed := rl.FailClosed(true)
		p.logger.WarnContext(ctx, "rate limit policy client is not configured",
			"namespace", rl.Namespace, "route", rl.RouteName, "fail_closed", failClosed)
		if failClosed {
			return time.Time{}, 0, errRateLimitUnavailable
		}

		return time.Now().UTC(), 0, nil
	}

	decision := p.rateLimiter.CheckWithReserve(ctx, bridge.ScopeModelRoute, rl, tokenReserve, leaseID)
	if decision.Err != nil {
		if errors.Is(decision.Err, context.DeadlineExceeded) {
			return time.Time{}, 0, errDeadlineExceeded
		}

		return time.Time{}, 0, errCanceled
	}

	if decision.Unavailable {
		return time.Time{}, 0, errRateLimitUnavailable
	}

	if decision.Allowed {
		return decision.AdmittedAt, decision.ReservedTokens, nil
	}

	return time.Time{}, 0, &httpError{
		status:     http.StatusTooManyRequests,
		reason:     "RATE_LIMIT_EXCEEDED",
		code:       "rate_limit_exceeded",
		message:    "rate limit exceeded",
		retryAfter: bridge.RetryAfterHeader(decision.RetryAfter),
	}
}

func (p *Proxy) reconcileTokenUsage(
	ctx context.Context,
	leaseID string,
	admittedAt time.Time,
	actualTokens, reservedTokens, inputTokens, outputTokens int64,
	provider, model string,
	resolution snapshot.ModelResolution,
) {
	if p.rateLimiter == nil {
		return
	}

	if actualTokens == 0 && reservedTokens == 0 && inputTokens == 0 && outputTokens == 0 {
		return
	}

	p.rateLimiter.ReconcileUsage(ctx, leaseID, admittedAt, actualTokens, reservedTokens, resolution.RateLimit, bridge.TokenUsageBilling{
		Namespace:    resolution.RateLimit.Namespace,
		ConsumerName: resolution.ConsumerName,
		Provider:     provider,
		Model:        model,
		InputTokens:  inputTokens,
		OutputTokens: outputTokens,
	})
}

func estimateReserveTokens(promptBytes int) int64 {
	const defaultOutputReserve = 512

	return max(int64(promptBytes)/3+defaultOutputReserve, 64)
}
