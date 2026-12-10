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
	subject := Subject{Scope: ScopeHTTPRoute, Namespace: "team-a", ID: "public.api"}
	first := counterKey(subject.hashTag(), "burst")
	second := counterKey(subject.hashTag(), "steady")

	const prefix = "ingate:rl:v1:{r:team-a:http_route:public.api}:"
	if first != prefix+"burst" || second != prefix+"steady" {
		t.Errorf("counter keys = %q and %q, want distinct rule keys with route hash tag %q", first, second, prefix)
	}

	other := Subject{Scope: ScopeHTTPRoute, Namespace: "team-b", ID: subject.ID}
	if got := counterKey(other.hashTag(), "burst"); got == first {
		t.Errorf("different namespaces share counter key %q", got)
	}
}

func TestAllowRequestsRefillsGCRABurst(t *testing.T) {
	engine, server := newTestEngine(t)
	now := time.Unix(1800000000, 0)
	subject := Subject{Scope: ScopeHTTPRoute, Namespace: "team-a", ID: "api"}
	rules := []Rule{{Name: "burst", Window: WindowSecond, Limit: 2, Hits: 2}}

	first := allow(t, engine, subject, rules)
	if !first.Allowed || first.Results[0] != (RuleResult{Allowed: true, ResetAfter: time.Second}) || first.RetryAfter != 0 {
		t.Fatalf("initial burst = %+v, want two allowed hits and one-second full reset", first)
	}

	wantKey := "rate:" + counterKey(subject.hashTag(), rules[0].Name)
	if !server.Exists(wantKey) {
		t.Fatalf("keys = %v, want %q", server.Keys(), wantKey)
	}

	server.SetTime(now.Add(250 * time.Millisecond))
	rules[0].Hits = 1
	denied := allow(t, engine, subject, rules)
	if denied.Allowed || denied.FirstDeniedRule != "burst" || denied.RetryAfter != 250*time.Millisecond ||
		denied.Results[0] != (RuleResult{ResetAfter: 750 * time.Millisecond}) {
		t.Fatalf("request after 250ms = %+v, want denied with 250ms retry and 750ms full reset", denied)
	}

	server.SetTime(now.Add(500 * time.Millisecond))
	refilled := allow(t, engine, subject, rules)
	if !refilled.Allowed || refilled.Results[0] != (RuleResult{Allowed: true, ResetAfter: time.Second}) || refilled.RetryAfter != 0 {
		t.Errorf("request after 500ms = %+v, want one replenished hit", refilled)
	}
}

func TestAllowRequestsEvaluatesAllRulesInOrder(t *testing.T) {
	engine, _ := newTestEngine(t)
	subject := Subject{Scope: ScopeHTTPRoute, Namespace: "team-a", ID: "api"}
	rules := []Rule{
		{Name: "burst", Window: WindowSecond, Limit: 1, Hits: 1},
		{Name: "steady", Window: WindowMinute, Limit: 2, Hits: 1},
	}

	first := allow(t, engine, subject, rules)
	if !first.Allowed || len(first.Results) != 2 || first.Results[0].Remaining != 0 || first.Results[1].Remaining != 1 {
		t.Fatalf("initial decision = %+v, want both rules allowed with remaining [0 1]", first)
	}

	second := allow(t, engine, subject, rules)
	if second.Allowed || second.FirstDeniedRule != "burst" || second.RetryAfter != time.Second ||
		second.Results[0].Allowed || !second.Results[1].Allowed || second.Results[1].Remaining != 0 {
		t.Fatalf("second decision = %+v, want burst denial and minute rule charged", second)
	}

	third := allow(t, engine, subject, rules)
	if third.Allowed || third.FirstDeniedRule != "burst" || third.RetryAfter != 30*time.Second ||
		third.Results[0].Allowed || third.Results[1].Allowed {
		t.Errorf("third decision = %+v, want both denied with burst first and retry in 30s", third)
	}

	reversed := allow(t, engine, subject, []Rule{rules[1], rules[0]})
	if reversed.FirstDeniedRule != "steady" || reversed.RetryAfter != 30*time.Second {
		t.Errorf("reversed decision = %+v, want steady first and retry in 30s", reversed)
	}
}

func TestAllowRequestsKeepsGCRAStateWhenRateChanges(t *testing.T) {
	engine, server := newTestEngine(t)
	subject := Subject{Scope: ScopeHTTPRoute, Namespace: "team-a", ID: "api"}
	rules := []Rule{{Name: "burst", Window: WindowSecond, Limit: 2, Hits: 2}}

	if first := allow(t, engine, subject, rules); !first.Allowed {
		t.Fatalf("initial decision = %+v, want allowed", first)
	}

	rules[0].Limit, rules[0].Hits = 4, 1
	decision := allow(t, engine, subject, rules)
	if decision.Allowed || decision.RetryAfter != 250*time.Millisecond || len(server.Keys()) != 1 {
		t.Errorf("updated rate decision = %+v, keys = %v, want one retained state and 250ms retry", decision, server.Keys())
	}
}

func TestValidateRejectsInvalidParameters(t *testing.T) {
	subject := Subject{Scope: ScopeHTTPRoute, Namespace: "team-a", ID: "api"}
	valid := Rule{Name: "burst", Window: WindowSecond, Limit: 1, Hits: 1}
	tests := []struct {
		name    string
		subject Subject
		rules   []Rule
	}{
		{"empty rules", subject, nil},
		{"unsupported scope", Subject{Scope: "consumer", Namespace: subject.Namespace, ID: subject.ID}, []Rule{valid}},
		{"invalid namespace", Subject{Scope: subject.Scope, Namespace: "x:y", ID: subject.ID}, []Rule{valid}},
		{"long namespace", Subject{Scope: subject.Scope, Namespace: strings.Repeat("a", 64), ID: subject.ID}, []Rule{valid}},
		{"unsafe id", Subject{Scope: subject.Scope, Namespace: subject.Namespace, ID: "api}{tag"}, []Rule{valid}},
		{"invalid subdomain", Subject{Scope: subject.Scope, Namespace: subject.Namespace, ID: "api\u00a0v1"}, []Rule{valid}},
		{"long id", Subject{Scope: subject.Scope, Namespace: subject.Namespace, ID: strings.Repeat("a", 254)}, []Rule{valid}},
		{"invalid name", subject, []Rule{{Name: "a b", Window: WindowSecond, Limit: 1, Hits: 1}}},
		{"long name", subject, []Rule{{Name: strings.Repeat("a", 33), Window: WindowSecond, Limit: 1, Hits: 1}}},
		{"invalid window", subject, []Rule{{Name: "burst", Window: "day", Limit: 1, Hits: 1}}},
		{"negative limit", subject, []Rule{{Name: "burst", Window: WindowSecond, Limit: -1, Hits: 1}}},
		{"over maximum limit", subject, []Rule{{Name: "burst", Window: WindowSecond, Limit: MaxLimit + 1, Hits: 1}}},
		{"zero hits", subject, []Rule{{Name: "burst", Window: WindowSecond, Limit: 1}}},
		{"duplicate name", subject, []Rule{valid, {Name: valid.Name, Window: WindowMinute, Limit: 1, Hits: 1}}},
		{"duplicate window", subject, []Rule{valid, {Name: "other", Window: WindowSecond, Limit: 1, Hits: 1}}},
		{"too many rules", subject, make([]Rule, MaxRules+1)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.subject != subject {
				if err := tt.subject.Validate(); err == nil {
					t.Error("Subject.Validate() accepted an invalid subject")
				}

				return
			}

			if err := ValidateRules(tt.rules); err == nil {
				t.Error("ValidateRules() accepted invalid rules")
			}
		})
	}

	if err := (Subject{Scope: subject.Scope, Namespace: strings.Repeat("a", 63), ID: "api.v1"}).Validate(); err != nil {
		t.Errorf("valid subject: %v", err)
	}

	if err := ValidateRules([]Rule{{Name: strings.Repeat("a", 32), Window: WindowMinute, Limit: min(int64(MaxLimit), math.MaxInt), Hits: 1}}); err != nil {
		t.Errorf("valid maximum rule: %v", err)
	}
}

func TestAllowRequestsPropagatesRedisErrorAfterEarlierRule(t *testing.T) {
	server := miniredis.RunT(t)
	client := newTestClient(t, server)
	engine := New(client)
	subject := Subject{Scope: ScopeHTTPRoute, Namespace: "team-a", ID: "api"}
	rules := []Rule{
		{Name: "burst", Window: WindowSecond, Limit: 1, Hits: 1},
		{Name: "steady", Window: WindowMinute, Limit: 30, Hits: 1},
	}
	firstKey := "rate:" + counterKey(subject.hashTag(), rules[0].Name)
	badKey := "rate:" + counterKey(subject.hashTag(), rules[1].Name)
	if err := client.LPush(t.Context(), badKey, "not a GCRA timestamp").Err(); err != nil {
		t.Fatal(err)
	}

	decision, err := engine.AllowRequests(t.Context(), subject, rules)
	if err == nil || !strings.Contains(err.Error(), "WRONGTYPE") || decision.Allowed || len(decision.Results) != 0 {
		t.Errorf("AllowRequests() = %+v, %v, want Redis WRONGTYPE and no decision", decision, err)
	}

	if !server.Exists(firstKey) {
		t.Errorf("first rule key %q is missing after the second rule failed", firstKey)
	}
}

func newTestEngine(t *testing.T) (*Engine, *miniredis.Miniredis) {
	t.Helper()

	server := miniredis.RunT(t)
	server.SetTime(time.Unix(1800000000, 0))

	return New(newTestClient(t, server)), server
}

func newTestClient(t *testing.T, server *miniredis.Miniredis) *redis.Client {
	t.Helper()

	client := redis.NewClient(&redis.Options{Addr: server.Addr()})
	t.Cleanup(func() {
		if err := client.Close(); err != nil {
			t.Error(err)
		}
	})

	return client
}

func allow(t *testing.T, engine *Engine, subject Subject, rules []Rule) Decision {
	t.Helper()

	decision, err := engine.AllowRequests(t.Context(), subject, rules)
	if err != nil {
		t.Fatal(err)
	}

	return decision
}
