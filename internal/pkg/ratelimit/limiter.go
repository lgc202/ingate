// Package ratelimit 定义两阶段原子限流与 Token 配额契约、校验函数及故障降级装饰器。
// 具体实现位于子包：memory、redis。
package ratelimit

import (
	"context"
	"errors"
	"fmt"
	"time"
)

const minWindowDuration = time.Second

// Window 表示限流或配额的统计周期。
type Window string

const (
	// WindowSecond 表示 1 秒固定时间窗口。
	WindowSecond Window = "second"
	// WindowMinute 表示 1 分钟 UTC 固定时间窗口。
	WindowMinute Window = "minute"
	// WindowDay 表示 24 小时 UTC 自然日时间窗口。
	WindowDay Window = "day"
)

// FallbackMode 定义主限流后端故障时的降级策略。
type FallbackMode string

const (
	// FallbackBoundedLocal 按在线节点数将阈值缩放为 limit/N 后使用本地限流器。
	FallbackBoundedLocal FallbackMode = "bounded_local"
	// FallbackFailOpen 主后端故障时放行请求并标记 Degraded。
	FallbackFailOpen FallbackMode = "fail_open"
	// FallbackFailClosed 主后端故障时拒绝请求并标记 Degraded。
	FallbackFailClosed FallbackMode = "fail_closed"
)

// Rule 定义一条请求频率或 Token 配额规则。
type Rule struct {
	Name   string
	Window Window
	Limit  int64
}

// CheckRequest 描述一次准入判定与可选 Token 预扣输入。
type CheckRequest struct {
	Subject      string
	Rules        []Rule
	Hits         int64
	TokenRules   []Rule
	TokenReserve int64
	LeaseID      string
	LeaseTTL     time.Duration
}

// Decision 描述准入判定结果。
type Decision struct {
	Allowed    bool
	Remaining  int64
	RetryAfter time.Duration
	AdmittedAt time.Time
	Reserved   int64
	Degraded   bool
	FailedRule string
}

// ReconcileRequest 描述流式/异步响应结束后的幂等 Token 结算输入。
type ReconcileRequest struct {
	Subject        string
	EventID        string
	AdmittedAt     time.Time
	TokenRules     []Rule
	ActualTokens   int64
	ReservedTokens int64
}

// Limiter 定义两阶段原子限流与 Token 配额接缝（生命周期由组合根管理，不暴露 Close）。
type Limiter interface {
	Allow(ctx context.Context, req CheckRequest) (Decision, error)
	Reconcile(ctx context.Context, req ReconcileRequest) error
}

// ValidateCheckRequest 校验准入判定请求的基础不变量。
func ValidateCheckRequest(req CheckRequest) error {
	if req.Subject == "" {
		return errors.New("rate limit subject is required")
	}

	if len(req.Rules) == 0 && len(req.TokenRules) == 0 {
		return errors.New("at least one rate limit or token rule is required")
	}

	if req.Hits < 0 {
		return errors.New("rate limit hits must not be negative")
	}

	if req.TokenReserve < 0 {
		return errors.New("token reserve must not be negative")
	}

	for i, r := range req.Rules {
		if err := validateRule(r); err != nil {
			return fmt.Errorf("rule %d: %w", i+1, err)
		}
	}

	for i, r := range req.TokenRules {
		if err := validateRuleIdentity(r); err != nil {
			return fmt.Errorf("token rule %d: %w", i+1, err)
		}
	}

	return nil
}

// ValidateReconcileRequest 校验 Token 结算请求的基础不变量。
func ValidateReconcileRequest(req ReconcileRequest) error {
	if req.Subject == "" {
		return errors.New("reconcile subject is required")
	}

	if req.EventID == "" {
		return errors.New("reconcile event ID is required")
	}

	if req.ActualTokens < 0 || req.ReservedTokens < 0 {
		return errors.New("token counts must not be negative")
	}

	for i, r := range req.TokenRules {
		if err := validateRuleIdentity(r); err != nil {
			return fmt.Errorf("token rule %d: %w", i+1, err)
		}
	}

	return nil
}

// WindowBounds 返回指定时间点所属固定窗口的起止 UTC 时间。
func WindowBounds(at time.Time, window Window) (time.Time, time.Time) {
	utc := at.UTC()
	switch window {
	case WindowDay:
		start := utc.Truncate(24 * time.Hour)
		return start, start.Add(24 * time.Hour)
	case WindowMinute:
		start := utc.Truncate(time.Minute)
		return start, start.Add(time.Minute)
	default:
		start := utc.Truncate(minWindowDuration)
		return start, start.Add(minWindowDuration)
	}
}

// BucketKey 构造带 hash tag 的统一计数桶键名，确保同一主体的全部键落在同一 Redis Cluster slot。
func BucketKey(kind, subject, ruleName string, windowStart time.Time) string {
	return fmt.Sprintf("ingate:rl:v2:{%s}:%s:%s:%d", subject, kind, ruleName, windowStart.Unix())
}

func validateRule(r Rule) error {
	if err := validateRuleIdentity(r); err != nil {
		return err
	}

	if r.Limit <= 0 {
		return errors.New("rule limit must be positive")
	}

	return nil
}

func validateRuleIdentity(r Rule) error {
	if r.Name == "" {
		return errors.New("rule name is required")
	}

	switch r.Window {
	case WindowSecond, WindowMinute, WindowDay:
		return nil
	default:
		return fmt.Errorf("unsupported window %q", r.Window)
	}
}
