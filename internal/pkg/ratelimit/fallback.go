package ratelimit

import (
	"context"
	"log/slog"
	"time"
)

// Fallback 为主 Limiter 包装故障降级策略（按在线节点数 limit/N 本地降级、FailOpen 或 FailClosed）。
type Fallback struct {
	primary   Limiter
	local     Limiter
	mode      FallbackMode
	peerCount func() int
	minNodes  int
	logger    *slog.Logger
	now       func() time.Time
}

// NewFallback 构造带故障降级的 Limiter 装饰器。
// peerCount 返回最近一次控制面心跳确认的在线节点数，minNodes 保证失联时缩放分母下限不低于 1。
// 使用 FallbackBoundedLocal 时调用方应显式传入 local 实现；未提供时自动退化为 FailClosed 以避免放穿。
func NewFallback(
	primary Limiter,
	local Limiter,
	mode FallbackMode,
	peerCount func() int,
	minNodes int,
	logger *slog.Logger,
) *Fallback {
	if minNodes < 1 {
		minNodes = 1
	}

	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}

	return &Fallback{
		primary:   primary,
		local:     local,
		mode:      mode,
		peerCount: peerCount,
		minNodes:  minNodes,
		logger:    logger,
		now:       time.Now,
	}
}

// Allow 优先执行主限流器；主限流器失败时按配置的 FallbackMode 降级处理。
func (f *Fallback) Allow(ctx context.Context, req CheckRequest) (Decision, error) {
	decision, err := f.primary.Allow(ctx, req)
	if err == nil {
		return decision, nil
	}

	f.logger.WarnContext(ctx, "primary rate limiter unavailable, applying fallback", "mode", f.mode, "subject", req.Subject, "error", err)

	switch f.mode {
	case FallbackFailOpen:
		return Decision{
			Allowed:    true,
			AdmittedAt: f.now().UTC(),
			Reserved:   req.TokenReserve,
			Degraded:   true,
		}, nil
	case FallbackFailClosed:
		return Decision{
			Allowed:    false,
			AdmittedAt: f.now().UTC(),
			Degraded:   true,
		}, nil
	default:
		if f.local == nil {
			return Decision{
				Allowed:    false,
				AdmittedAt: f.now().UTC(),
				Degraded:   true,
			}, nil
		}

		scaled := f.scaleRequest(req)
		localDecision, localErr := f.local.Allow(ctx, scaled)
		if localErr != nil {
			return Decision{}, localErr
		}

		localDecision.Degraded = true

		return localDecision, nil
	}
}

// Reconcile 优先回写主限流器；失败且处于本地有界降级模式时同步结算本地状态。
func (f *Fallback) Reconcile(ctx context.Context, req ReconcileRequest) error {
	err := f.primary.Reconcile(ctx, req)
	if err == nil {
		return nil
	}

	f.logger.WarnContext(ctx, "primary rate limiter reconcile failed", "mode", f.mode, "subject", req.Subject, "error", err)

	if f.mode == FallbackBoundedLocal && f.local != nil {
		return f.local.Reconcile(ctx, f.scaleReconcile(req))
	}

	return nil
}

func (f *Fallback) effectiveNodes() int {
	nodes := f.minNodes
	if f.peerCount != nil {
		if current := f.peerCount(); current > nodes {
			nodes = current
		}
	}

	return max(nodes, 1)
}

func (f *Fallback) scaleRequest(req CheckRequest) CheckRequest {
	divisor := int64(f.effectiveNodes())
	scaled := req
	scaled.Rules = scaleRules(req.Rules, divisor)
	scaled.TokenRules = scaleRules(req.TokenRules, divisor)

	return scaled
}

func (f *Fallback) scaleReconcile(req ReconcileRequest) ReconcileRequest {
	divisor := int64(f.effectiveNodes())
	scaled := req
	scaled.TokenRules = scaleRules(req.TokenRules, divisor)

	return scaled
}

func scaleRules(rules []Rule, divisor int64) []Rule {
	if len(rules) == 0 {
		return nil
	}

	out := make([]Rule, len(rules))
	for i, r := range rules {
		out[i] = Rule{
			Name:   r.Name,
			Window: r.Window,
			Limit:  max(r.Limit/divisor, 1),
		}
	}

	return out
}
