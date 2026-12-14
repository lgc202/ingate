// Package ratelimit 实现 Envoy HTTP 限流策略服务，基于 Redis GCRA 执行路由请求额度判定。
package ratelimit

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"
	"unicode"

	"github.com/go-redis/redis_rate/v10"
	"github.com/redis/go-redis/v9"

	pkgrl "github.com/lgc202/ingate/internal/pkg/ratelimit"
)

const (
	// maxRules 是每个主体最多允许同时判定的规则数。
	maxRules = 8
	// maxLimit 是规则支持的最大额度。
	maxLimit = 1_000_000_000_000
)

type subjectScope string

const (
	scopeHTTPRoute  subjectScope = pkgrl.ScopeHTTPRoute
	scopeModelRoute subjectScope = "model_route"
	scopeMCPRoute   subjectScope = "mcp_route"
	scopeConsumer   subjectScope = "consumer"
)

// subject 标识共享计数的限流主体。ID 为路由名或调用方 UID。
type subject struct {
	scope     subjectScope
	namespace string
	id        string
}

type rateWindow string

const (
	windowSecond rateWindow = "second"
	windowMinute rateWindow = "minute"
	windowDay    rateWindow = "day"
)

// rule 是一条稳定命名的请求额度规则，hits 是本次请求要消耗的数量。
type rule struct {
	name   string
	window rateWindow
	limit  int64
	hits   int64
}

// decision 保存同一主体的判定结果，results 顺序与输入规则一致。
type decision struct {
	retryAfter time.Duration
	results    []ruleResult
}

// ruleResult 保存规则判定、瞬时可用额度和恢复到满额所需的时间。
type ruleResult struct {
	allowed    bool
	remaining  int64
	resetAfter time.Duration
}

// rateLimiter 对同一路由的每条规则独立判定并扣减额度。
type rateLimiter struct {
	limiter *redis_rate.Limiter
}

func newRateLimiter(client redis.UniversalClient) *rateLimiter {
	return &rateLimiter{limiter: redis_rate.NewLimiter(client)}
}

// allowRequests 按声明顺序判定已校验的主体和规则。已通过的规则保留扣减结果。
func (l *rateLimiter) allowRequests(ctx context.Context, target subject, rules []rule) (decision, error) {
	tag := target.hashTag()
	outcome := decision{results: make([]ruleResult, 0, len(rules))}
	for _, r := range rules {
		period := time.Second
		if r.window == windowMinute {
			period = time.Minute
		}

		limit := redis_rate.Limit{Rate: int(r.limit), Burst: int(r.limit), Period: period}
		result, err := l.limiter.AllowN(ctx, counterKey(tag, r.name), limit, int(r.hits))
		if err != nil {
			return decision{}, fmt.Errorf("evaluate rate limit rule: %w", err)
		}

		allowed := result.Allowed == int(r.hits)
		if !allowed {
			outcome.retryAfter = max(outcome.retryAfter, result.RetryAfter)
		}

		outcome.results = append(outcome.results, ruleResult{
			allowed: allowed, remaining: int64(result.Remaining), resetAfter: result.ResetAfter,
		})
	}

	return outcome, nil
}

func (s subject) validate() error {
	switch s.scope {
	case scopeHTTPRoute, scopeModelRoute, scopeMCPRoute, scopeConsumer:
	default:
		return errors.New("invalid rate limit scope")
	}

	if !validKeyPart(s.namespace, 63) {
		return errors.New("invalid rate limit namespace")
	}

	if !validKeyPart(s.id, 253) {
		return errors.New("invalid rate limit subject id")
	}

	return nil
}

func (s subject) hashTag() string {
	return "r:" + s.namespace + ":" + string(s.scope) + ":" + s.id
}

// validateRules 校验同一主体的规则集合。规则名与周期各自唯一。
func validateRules(rules []rule) error {
	if len(rules) == 0 || len(rules) > maxRules {
		return fmt.Errorf("rate limit rules must contain 1 to %d entries", maxRules)
	}

	names := make(map[string]bool, len(rules))
	windows := make(map[rateWindow]bool, len(rules))
	for i, r := range rules {
		if err := r.validate(); err != nil {
			return fmt.Errorf("rule %d: %w", i+1, err)
		}

		if names[r.name] || windows[r.window] {
			return fmt.Errorf("rule %d has a duplicate name or window", i+1)
		}

		names[r.name], windows[r.window] = true, true
	}

	return nil
}

func (r rule) validate() error {
	if !validKeyPart(r.name, 32) {
		return errors.New("invalid rate limit rule name")
	}

	if r.window != windowSecond && r.window != windowMinute {
		return errors.New("invalid rate limit window")
	}

	if r.limit < 1 || r.limit > min(int64(maxLimit), math.MaxInt) || r.hits < 1 || r.hits > math.MaxInt {
		return errors.New("invalid rate limit limit or hits")
	}

	return nil
}

func counterKey(tag, ruleName string) string {
	return "ingate:rl:v1:{" + tag + "}:" + ruleName
}

func validKeyPart(value string, maxBytes int) bool {
	return len(value) > 0 && len(value) <= maxBytes && !strings.ContainsFunc(value, func(r rune) bool {
		return r == ':' || r == '{' || r == '}' || unicode.IsSpace(r)
	})
}
