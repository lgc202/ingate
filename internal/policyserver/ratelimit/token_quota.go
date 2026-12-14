package ratelimit

import (
	"context"
	"fmt"
	"strconv"
	"time"

	"github.com/redis/go-redis/v9"
)

const (
	maxRecordTokens        = 1_000_000_000
	tokenDedupTTLSeconds   = int64(600)
	tokenMinuteGracePeriod = 2 * time.Minute
	tokenDayGracePeriod    = 2 * time.Hour
)

// recordTokensScript 在同一 hash slot 内原子校验幂等键并向当前准入窗口的各配额桶累加 Token。
// 参数约定：KEYS[1] 与 ARGV[1] 为去重键与 TTL，KEYS[2..N] 与 ARGV[2..N] 为各配额桶与 TTL，ARGV[N+1] 为 tokens。
// 首次写入或缺少 TTL 时设置桶过期时间；重复 event_id 直接返回 0，避免超时重试多扣。
var recordTokensScript = redis.NewScript(`
if #ARGV ~= #KEYS + 1 then
  return redis.error_reply("ERR invalid argument count")
end
if not redis.call("SET", KEYS[1], "1", "EX", tonumber(ARGV[1]), "NX") then
  return 0
end
local tokens = tonumber(ARGV[#KEYS + 1])
for i = 2, #KEYS do
  local total = redis.call("INCRBY", KEYS[i], tokens)
  local ttl = tonumber(ARGV[i])
  if total == tokens or redis.call("TTL", KEYS[i]) < 0 then
    redis.call("EXPIRE", KEYS[i], ttl)
  end
end
return 1
`)

type tokenRule struct {
	name   string
	window rateWindow
	limit  int64
}

type tokenQuota struct {
	client redis.UniversalClient
	now    func() time.Time
}

func newTokenQuota(client redis.UniversalClient) *tokenQuota {
	return &tokenQuota{
		client: client,
		now:    time.Now,
	}
}

// checkTokens 只读查询同一主体在当前 UTC 分钟/自然日窗口的已用 Token，不修改任何计数。
func (q *tokenQuota) checkTokens(ctx context.Context, target subject, rules []tokenRule, now time.Time) (decision, error) {
	tag := target.hashTag()
	keys := make([]string, len(rules))
	ends := make([]time.Time, len(rules))
	for i, item := range rules {
		start, end, _ := tokenWindowBounds(now, item.window)
		keys[i] = tokenBucketKey(tag, item.name, start)
		ends[i] = end
	}

	values, err := q.client.MGet(ctx, keys...).Result()
	if err != nil {
		return decision{}, fmt.Errorf("read token quota counters: %w", err)
	}

	outcome := decision{results: make([]ruleResult, 0, len(rules))}
	for i, item := range rules {
		used, err := parseRedisInt64(values[i])
		if err != nil {
			return decision{}, fmt.Errorf("parse token quota counter %q: %w", item.name, err)
		}

		remaining := max(item.limit-used, 0)
		resetAfter := max(ends[i].Sub(now), time.Millisecond)
		allowed := used < item.limit
		if !allowed {
			outcome.retryAfter = max(outcome.retryAfter, resetAfter)
		}

		outcome.results = append(outcome.results, ruleResult{
			allowed:    allowed,
			remaining:  remaining,
			resetAfter: resetAfter,
		})
	}

	return outcome, nil
}

// recordTokens 按准入时间归属窗口与 eventID 幂等累加实际消耗的 Token 总量。
func (q *tokenQuota) recordTokens(
	ctx context.Context,
	eventID string,
	admittedAt time.Time,
	tokens int64,
	target subject,
	rules []tokenRule,
) error {
	tag := target.hashTag()
	keys := make([]string, 0, len(rules)+1)
	args := make([]any, 0, len(rules)+2)
	keys = append(keys, tokenDedupKey(tag, eventID))
	args = append(args, tokenDedupTTLSeconds)

	for _, item := range rules {
		start, _, ttl := tokenWindowBounds(admittedAt, item.window)
		keys = append(keys, tokenBucketKey(tag, item.name, start))
		args = append(args, int64(ttl/time.Second))
	}

	args = append(args, tokens)

	if err := recordTokensScript.Run(ctx, q.client, keys, args...).Err(); err != nil {
		return fmt.Errorf("record token quota usage: %w", err)
	}

	return nil
}

func tokenWindowBounds(at time.Time, window rateWindow) (time.Time, time.Time, time.Duration) {
	utc := at.UTC()
	if window == windowDay {
		start := utc.Truncate(24 * time.Hour)
		return start, start.Add(24 * time.Hour), 24*time.Hour + tokenDayGracePeriod
	}

	start := utc.Truncate(time.Minute)

	return start, start.Add(time.Minute), time.Minute + tokenMinuteGracePeriod
}

func tokenBucketKey(tag, ruleName string, windowStart time.Time) string {
	return "ingate:tq:v1:{" + tag + "}:" + ruleName + ":" + strconv.FormatInt(windowStart.Unix(), 10)
}

func tokenDedupKey(tag, eventID string) string {
	return "ingate:tq:v1:{" + tag + "}:dedup:" + eventID
}

func parseRedisInt64(raw any) (int64, error) {
	if raw == nil {
		return 0, nil
	}

	text, ok := raw.(string)
	if !ok {
		return 0, fmt.Errorf("unexpected Redis value type %T", raw)
	}

	return strconv.ParseInt(text, 10, 64)
}
