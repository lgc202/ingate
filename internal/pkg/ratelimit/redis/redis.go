// Package redis 提供基于单条原子 Lua 脚本的分布式两阶段限流与 Token 配额实现。
package redis

import (
	"context"
	"fmt"
	"time"

	goredis "github.com/redis/go-redis/v9"

	"github.com/lgc202/ingate/internal/pkg/ratelimit"
)

const (
	defaultLeaseTTLSeconds = int64(180)
	defaultDedupTTLSeconds = int64(600)
	windowGraceSeconds     = int64(60)
)

var _ ratelimit.Limiter = (*Limiter)(nil)

// allowScript 在同一 hash slot 内单次 RTT 原子判定全部请求与 Token 规则并执行预扣。
// KEYS 排列：[reqKeys (reqCount 个), tokKeys (tokCount 个), 可选 leaseKey]
// ARGV 排列：[reqCount, tokCount, hits, reserve, leaseTTLSeconds, reqLimits..., reqTTLs..., tokLimits..., tokTTLs...]
// 返回值：{allowed(1/0), failedIdx(1-based 或 0), remaining}
var allowScript = goredis.NewScript(`
local reqCount = tonumber(ARGV[1])
local tokCount = tonumber(ARGV[2])
local hits = tonumber(ARGV[3])
local reserve = tonumber(ARGV[4])
local leaseTTL = tonumber(ARGV[5])

local base = 5
local minRemaining = -1

for i = 1, reqCount do
  local used = tonumber(redis.call("GET", KEYS[i]) or "0")
  local limit = tonumber(ARGV[base + i])
  if used + hits > limit then
    local rem = limit - used
    if rem < 0 then rem = 0 end
    return {0, i, rem}
  end
  local rem = limit - (used + hits)
  if minRemaining < 0 or rem < minRemaining then
    minRemaining = rem
  end
end

local tokLimitBase = base + reqCount * 2
for i = 1, tokCount do
  local keyIdx = reqCount + i
  local used = tonumber(redis.call("GET", KEYS[keyIdx]) or "0")
  local limit = tonumber(ARGV[tokLimitBase + i])
  if used + reserve > limit then
    local rem = limit - used
    if rem < 0 then rem = 0 end
    return {0, reqCount + i, rem}
  end
  local rem = limit - (used + reserve)
  if minRemaining < 0 or rem < minRemaining then
    minRemaining = rem
  end
end

for i = 1, reqCount do
  local total = redis.call("INCRBY", KEYS[i], hits)
  local ttl = tonumber(ARGV[base + reqCount + i])
  if total == hits or redis.call("TTL", KEYS[i]) < 0 then
    redis.call("EXPIRE", KEYS[i], ttl)
  end
end

if reserve > 0 then
  for i = 1, tokCount do
    local keyIdx = reqCount + i
    local total = redis.call("INCRBY", KEYS[keyIdx], reserve)
    local ttl = tonumber(ARGV[tokLimitBase + tokCount + i])
    if total == reserve or redis.call("TTL", KEYS[keyIdx]) < 0 then
      redis.call("EXPIRE", KEYS[keyIdx], ttl)
    end
  end
  if #KEYS > reqCount + tokCount and leaseTTL > 0 then
    redis.call("SET", KEYS[reqCount + tokCount + 1], tostring(reserve), "EX", leaseTTL)
  end
end

if minRemaining < 0 then
  minRemaining = 0
end
return {1, 0, minRemaining}
`)

// reconcileScript 在同一 hash slot 内按 EventID 幂等执行 Token 多退少补，并防止计数桶跌破 0。
// KEYS 排列：[dedupKey, leaseKey, tokKeys...]
// ARGV 排列：[dedupTTLSeconds, delta, tokTTLs...]
var reconcileScript = goredis.NewScript(`
local dedupTTL = tonumber(ARGV[1])
local delta = tonumber(ARGV[2])

if not redis.call("SET", KEYS[1], "1", "EX", dedupTTL, "NX") then
  return 0
end

redis.call("DEL", KEYS[2])

for i = 3, #KEYS do
  local cur = tonumber(redis.call("GET", KEYS[i]) or "0")
  local nextVal = cur + delta
  if nextVal < 0 then
    nextVal = 0
  end
  local ttl = tonumber(ARGV[i])
  redis.call("SET", KEYS[i], tostring(nextVal), "EX", ttl)
end

return 1
`)

// Limiter 使用 Redis Lua 脚本实现分布式两阶段限流与 Token 配额。
type Limiter struct {
	client goredis.UniversalClient
	now    func() time.Time
}

// New 构造基于 Redis 的分布式限流器。
func New(client goredis.UniversalClient) *Limiter {
	return NewWithClock(client, time.Now)
}

// NewWithClock 使用指定时钟函数构造基于 Redis 的分布式限流器。
func NewWithClock(client goredis.UniversalClient, now func() time.Time) *Limiter {
	if now == nil {
		now = time.Now
	}

	return &Limiter{
		client: client,
		now:    now,
	}
}

// Allow 通过单条 Lua 脚本原子判定全部规则并执行 Token 预扣。
func (l *Limiter) Allow(ctx context.Context, req ratelimit.CheckRequest) (ratelimit.Decision, error) {
	if err := ratelimit.ValidateCheckRequest(req); err != nil {
		return ratelimit.Decision{}, err
	}

	now := l.now().UTC()
	hits := req.Hits
	if hits == 0 && len(req.Rules) > 0 {
		hits = 1
	}

	reqCount := len(req.Rules)
	tokCount := len(req.TokenRules)
	hasLease := req.LeaseID != "" && req.TokenReserve > 0

	keys := make([]string, 0, reqCount+tokCount+1)
	reqLimits := make([]any, reqCount)
	reqTTLs := make([]any, reqCount)
	reqEnds := make([]time.Time, reqCount)

	for i, r := range req.Rules {
		start, end := ratelimit.WindowBounds(now, r.Window)
		keys = append(keys, ratelimit.BucketKey("req", req.Subject, r.Name, start))
		reqLimits[i] = r.Limit
		reqTTLs[i] = bucketTTLSeconds(end.Sub(now))
		reqEnds[i] = end
	}

	tokLimits := make([]any, tokCount)
	tokTTLs := make([]any, tokCount)
	tokEnds := make([]time.Time, tokCount)

	for i, r := range req.TokenRules {
		start, end := ratelimit.WindowBounds(now, r.Window)
		keys = append(keys, ratelimit.BucketKey("tok", req.Subject, r.Name, start))
		tokLimits[i] = r.Limit
		tokTTLs[i] = bucketTTLSeconds(end.Sub(now))
		tokEnds[i] = end
	}

	leaseTTLSeconds := defaultLeaseTTLSeconds
	if req.LeaseTTL > 0 {
		leaseTTLSeconds = max(int64(req.LeaseTTL/time.Second), 1)
	}

	if hasLease {
		keys = append(keys, fmt.Sprintf("ingate:rl:v2:{%s}:lease:%s", req.Subject, req.LeaseID))
	}

	args := make([]any, 0, 5+reqCount*2+tokCount*2)
	args = append(args, reqCount, tokCount, hits, req.TokenReserve, leaseTTLSeconds)
	args = append(args, reqLimits...)
	args = append(args, reqTTLs...)
	args = append(args, tokLimits...)
	args = append(args, tokTTLs...)

	raw, err := allowScript.Run(ctx, l.client, keys, args...).Int64Slice()
	if err != nil {
		return ratelimit.Decision{}, fmt.Errorf("evaluate Redis rate limit: %w", err)
	}

	if len(raw) != 3 {
		return ratelimit.Decision{}, fmt.Errorf("unexpected Redis rate limit response length %d", len(raw))
	}

	allowed := raw[0] == 1
	failedIdx := int(raw[1])
	remaining := raw[2]

	if allowed {
		return ratelimit.Decision{
			Allowed:    true,
			Remaining:  remaining,
			AdmittedAt: now,
			Reserved:   req.TokenReserve,
		}, nil
	}

	var failedRule string
	var retryAfter time.Duration
	if failedIdx >= 1 && failedIdx <= reqCount {
		failedRule = req.Rules[failedIdx-1].Name
		retryAfter = max(reqEnds[failedIdx-1].Sub(now), time.Millisecond)
	} else if failedIdx > reqCount && failedIdx <= reqCount+tokCount {
		idx := failedIdx - reqCount - 1
		failedRule = req.TokenRules[idx].Name
		retryAfter = max(tokEnds[idx].Sub(now), time.Millisecond)
	}

	return ratelimit.Decision{
		Allowed:    false,
		Remaining:  remaining,
		RetryAfter: retryAfter,
		AdmittedAt: now,
		FailedRule: failedRule,
	}, nil
}

// Reconcile 通过单条 Lua 脚本按 EventID 幂等回写实际 Token 与预扣 Token 的差值。
func (l *Limiter) Reconcile(ctx context.Context, req ratelimit.ReconcileRequest) error {
	if err := ratelimit.ValidateReconcileRequest(req); err != nil {
		return err
	}

	if len(req.TokenRules) == 0 {
		return nil
	}

	now := l.now().UTC()
	admittedAt := req.AdmittedAt.UTC()
	if admittedAt.IsZero() {
		admittedAt = now
	}

	keys := make([]string, 0, len(req.TokenRules)+2)
	keys = append(
		keys,
		fmt.Sprintf("ingate:rl:v2:{%s}:settled:%s", req.Subject, req.EventID),
		fmt.Sprintf("ingate:rl:v2:{%s}:lease:%s", req.Subject, req.EventID),
	)

	args := make([]any, 0, len(req.TokenRules)+2)
	args = append(args, defaultDedupTTLSeconds, req.ActualTokens-req.ReservedTokens)

	for _, r := range req.TokenRules {
		start, end := ratelimit.WindowBounds(admittedAt, r.Window)
		keys = append(keys, ratelimit.BucketKey("tok", req.Subject, r.Name, start))
		args = append(args, bucketTTLSeconds(end.Sub(now)))
	}

	if err := reconcileScript.Run(ctx, l.client, keys, args...).Err(); err != nil {
		return fmt.Errorf("reconcile Redis token quota: %w", err)
	}

	return nil
}

func bucketTTLSeconds(remaining time.Duration) int64 {
	secs := int64(remaining/time.Second) + windowGraceSeconds
	if secs < windowGraceSeconds {
		return windowGraceSeconds
	}

	return secs
}
