// Package ratelimit 使用 Redis GCRA 判定 HTTP 路由的请求额度。
package ratelimit

import (
	"context"
	"fmt"
	"time"

	"github.com/go-redis/redis_rate/v10"
	"github.com/redis/go-redis/v9"
)

// Engine 对同一路由的每条规则独立判定并扣减额度。
type Engine struct {
	limiter *redis_rate.Limiter
}

// New 复用调用方持有的单节点、Sentinel 或 Cluster 客户端。
func New(client redis.UniversalClient) *Engine {
	return &Engine{limiter: redis_rate.NewLimiter(client)}
}

// AllowRequests 按声明顺序判定已校验的主体和规则。已通过的规则保留扣减结果。
func (e *Engine) AllowRequests(ctx context.Context, subject Subject, rules []Rule) (Decision, error) {
	tag := subject.hashTag()
	decision := Decision{Allowed: true, Results: make([]RuleResult, 0, len(rules))}
	for _, rule := range rules {
		period := time.Second
		if rule.Window == WindowMinute {
			period = time.Minute
		}

		limit := redis_rate.Limit{Rate: int(rule.Limit), Burst: int(rule.Limit), Period: period}
		result, err := e.limiter.AllowN(ctx, counterKey(tag, rule.Name), limit, int(rule.Hits))
		if err != nil {
			return Decision{}, fmt.Errorf("evaluate rate limit rule: %w", err)
		}

		allowed := result.Allowed == int(rule.Hits)
		if !allowed {
			if decision.Allowed {
				decision.FirstDeniedRule = rule.Name
				decision.Allowed = false
			}

			decision.RetryAfter = max(decision.RetryAfter, result.RetryAfter)
		}

		decision.Results = append(decision.Results, RuleResult{
			Allowed: allowed, Remaining: int64(result.Remaining), ResetAfter: result.ResetAfter,
		})
	}

	return decision, nil
}

func counterKey(tag, rule string) string {
	return "ingate:rl:v1:{" + tag + "}:" + rule
}
