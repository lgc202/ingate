package ratelimit

import (
	"math"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
)

func TestCounterKeysShareSubjectHashTag(t *testing.T) {
	target := subject{scope: scopeHTTPRoute, namespace: "team-a", id: "public.api"}
	first := counterKey(target.hashTag(), "burst")
	second := counterKey(target.hashTag(), "steady")

	const prefix = "ingate:rl:v1:{r:team-a:http_route:public.api}:"
	if first != prefix+"burst" || second != prefix+"steady" {
		t.Errorf("counter keys = %q and %q, want distinct rule keys with route hash tag %q", first, second, prefix)
	}

	other := subject{scope: scopeHTTPRoute, namespace: "team-b", id: target.id}
	if got := counterKey(other.hashTag(), "burst"); got == first {
		t.Errorf("different namespaces share counter key %q", got)
	}
}

func TestAllowRequestsRefillsGCRABurst(t *testing.T) {
	limiter, server := newTestLimiter(t)
	now := time.Unix(1800000000, 0)
	target := subject{scope: scopeHTTPRoute, namespace: "team-a", id: "api"}
	rules := []rule{{name: "burst", window: windowSecond, limit: 2, hits: 2}}

	first := allow(t, limiter, target, rules)
	if !first.results[0].allowed || first.results[0] != (ruleResult{allowed: true, resetAfter: time.Second}) || first.retryAfter != 0 {
		t.Fatalf("initial burst = %+v, want two allowed hits and one-second full reset", first)
	}

	wantKey := "rate:" + counterKey(target.hashTag(), rules[0].name)
	if !server.Exists(wantKey) {
		t.Fatalf("keys = %v, want %q", server.Keys(), wantKey)
	}

	server.SetTime(now.Add(250 * time.Millisecond))
	rules[0].hits = 1
	denied := allow(t, limiter, target, rules)
	if denied.results[0].allowed || denied.retryAfter != 250*time.Millisecond ||
		denied.results[0] != (ruleResult{resetAfter: 750 * time.Millisecond}) {
		t.Fatalf("request after 250ms = %+v, want denied with 250ms retry and 750ms full reset", denied)
	}

	server.SetTime(now.Add(500 * time.Millisecond))
	refilled := allow(t, limiter, target, rules)
	if !refilled.results[0].allowed || refilled.results[0] != (ruleResult{allowed: true, resetAfter: time.Second}) || refilled.retryAfter != 0 {
		t.Errorf("request after 500ms = %+v, want one replenished hit", refilled)
	}
}

func TestAllowRequestsEvaluatesAllRulesInOrder(t *testing.T) {
	limiter, _ := newTestLimiter(t)
	target := subject{scope: scopeHTTPRoute, namespace: "team-a", id: "api"}
	rules := []rule{
		{name: "burst", window: windowSecond, limit: 1, hits: 1},
		{name: "steady", window: windowMinute, limit: 2, hits: 1},
	}

	first := allow(t, limiter, target, rules)
	if !first.results[0].allowed || !first.results[1].allowed || first.results[0].remaining != 0 || first.results[1].remaining != 1 {
		t.Fatalf("initial decision = %+v, want both rules allowed with remaining [0 1]", first)
	}

	second := allow(t, limiter, target, rules)
	if second.results[0].allowed || !second.results[1].allowed || second.retryAfter != time.Second || second.results[1].remaining != 0 {
		t.Fatalf("second decision = %+v, want burst denial and minute rule charged", second)
	}

	third := allow(t, limiter, target, rules)
	if third.results[0].allowed || third.results[1].allowed || third.retryAfter != 30*time.Second {
		t.Errorf("third decision = %+v, want both denied with retry in 30s", third)
	}
}

func TestAllowRequestsKeepsGCRAStateWhenRateChanges(t *testing.T) {
	limiter, server := newTestLimiter(t)
	target := subject{scope: scopeHTTPRoute, namespace: "team-a", id: "api"}
	rules := []rule{{name: "burst", window: windowSecond, limit: 2, hits: 2}}

	if first := allow(t, limiter, target, rules); !first.results[0].allowed {
		t.Fatalf("initial decision = %+v, want allowed", first)
	}

	rules[0].limit, rules[0].hits = 4, 1
	outcome := allow(t, limiter, target, rules)
	if outcome.results[0].allowed || outcome.retryAfter != 250*time.Millisecond || len(server.Keys()) != 1 {
		t.Errorf("updated rate decision = %+v, keys = %v, want one retained state and 250ms retry", outcome, server.Keys())
	}
}

func TestValidateRejectsInvalidParameters(t *testing.T) {
	target := subject{scope: scopeHTTPRoute, namespace: "team-a", id: "api"}
	valid := rule{name: "burst", window: windowSecond, limit: 1, hits: 1}
	tests := []struct {
		name   string
		target subject
		rules  []rule
	}{
		{"empty rules", target, nil},
		{"unsupported scope", subject{scope: "unknown", namespace: target.namespace, id: target.id}, []rule{valid}},
		{"invalid namespace", subject{scope: target.scope, namespace: "x:y", id: target.id}, []rule{valid}},
		{"long namespace", subject{scope: target.scope, namespace: strings.Repeat("a", 64), id: target.id}, []rule{valid}},
		{"unsafe id", subject{scope: target.scope, namespace: target.namespace, id: "api}{tag"}, []rule{valid}},
		{"invalid subdomain", subject{scope: target.scope, namespace: target.namespace, id: "api\u00a0v1"}, []rule{valid}},
		{"long id", subject{scope: target.scope, namespace: target.namespace, id: strings.Repeat("a", 254)}, []rule{valid}},
		{"invalid name", target, []rule{{name: "a b", window: windowSecond, limit: 1, hits: 1}}},
		{"long name", target, []rule{{name: strings.Repeat("a", 33), window: windowSecond, limit: 1, hits: 1}}},
		{"invalid window", target, []rule{{name: "burst", window: "day", limit: 1, hits: 1}}},
		{"negative limit", target, []rule{{name: "burst", window: windowSecond, limit: -1, hits: 1}}},
		{"over maximum limit", target, []rule{{name: "burst", window: windowSecond, limit: maxLimit + 1, hits: 1}}},
		{"zero hits", target, []rule{{name: "burst", window: windowSecond, limit: 1}}},
		{"duplicate name", target, []rule{valid, {name: valid.name, window: windowMinute, limit: 1, hits: 1}}},
		{"duplicate window", target, []rule{valid, {name: "other", window: windowSecond, limit: 1, hits: 1}}},
		{"too many rules", target, make([]rule, maxRules+1)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.target != target {
				if err := tt.target.validate(); err == nil {
					t.Error("subject.validate() accepted an invalid subject")
				}

				return
			}

			if err := validateRules(tt.rules); err == nil {
				t.Error("validateRules() accepted invalid rules")
			}
		})
	}

	for _, scope := range []subjectScope{scopeHTTPRoute, scopeModelRoute, scopeMCPRoute, scopeConsumer} {
		if err := (subject{scope: scope, namespace: strings.Repeat("a", 63), id: "api.v1"}).validate(); err != nil {
			t.Errorf("valid subject scope %q: %v", scope, err)
		}
	}

	if err := validateRules([]rule{{name: strings.Repeat("a", 32), window: windowMinute, limit: min(int64(maxLimit), math.MaxInt), hits: 1}}); err != nil {
		t.Errorf("valid maximum rule: %v", err)
	}
}

func TestAllowRequestsPropagatesRedisErrorAfterEarlierRule(t *testing.T) {
	server := miniredis.RunT(t)
	client := newTestRedisClient(t, server)
	limiter := newRateLimiter(client)
	target := subject{scope: scopeHTTPRoute, namespace: "team-a", id: "api"}
	rules := []rule{
		{name: "burst", window: windowSecond, limit: 1, hits: 1},
		{name: "steady", window: windowMinute, limit: 30, hits: 1},
	}
	firstKey := "rate:" + counterKey(target.hashTag(), rules[0].name)
	badKey := "rate:" + counterKey(target.hashTag(), rules[1].name)
	if err := client.LPush(t.Context(), badKey, "not a GCRA timestamp").Err(); err != nil {
		t.Fatal(err)
	}

	outcome, err := limiter.allowRequests(t.Context(), target, rules)
	if err == nil || !strings.Contains(err.Error(), "WRONGTYPE") || len(outcome.results) != 0 {
		t.Errorf("allowRequests() = %+v, %v, want Redis WRONGTYPE and no decision", outcome, err)
	}

	if !server.Exists(firstKey) {
		t.Errorf("first rule key %q is missing after the second rule failed", firstKey)
	}
}

func newTestLimiter(t *testing.T) (*rateLimiter, *miniredis.Miniredis) {
	t.Helper()

	server := miniredis.RunT(t)
	server.SetTime(time.Unix(1800000000, 0))

	return newRateLimiter(newTestRedisClient(t, server)), server
}

func newTestRedisClient(t *testing.T, server *miniredis.Miniredis) *redis.Client {
	t.Helper()

	client := redis.NewClient(&redis.Options{Addr: server.Addr()})
	t.Cleanup(func() {
		if err := client.Close(); err != nil {
			t.Error(err)
		}
	})

	return client
}

func allow(t *testing.T, limiter *rateLimiter, target subject, rules []rule) decision {
	t.Helper()

	outcome, err := limiter.allowRequests(t.Context(), target, rules)
	if err != nil {
		t.Fatal(err)
	}

	return outcome
}
