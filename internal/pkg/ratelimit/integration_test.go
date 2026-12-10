//go:build integration

package ratelimit

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	redisclient "github.com/lgc202/ingate/internal/pkg/redis"
)

// INGATE_REDIS_TEST_CONFIG 使用 redisclient.Config 的 JSON，指向专用的 Redis 环境。
func TestRedisGCRAIntegration(t *testing.T) {
	raw := os.Getenv("INGATE_REDIS_TEST_CONFIG")
	if raw == "" {
		t.Skip("set INGATE_REDIS_TEST_CONFIG to test a dedicated Redis deployment")
	}

	var config redisclient.Config
	decoder := json.NewDecoder(strings.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&config); err != nil {
		t.Fatal("invalid INGATE_REDIS_TEST_CONFIG JSON")
	}

	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()

	first := newIntegrationEngine(t, ctx, config)
	second := newIntegrationEngine(t, ctx, config)
	subject := Subject{Scope: ScopeHTTPRoute, Namespace: "integration", ID: fmt.Sprintf("route-%d", time.Now().UnixNano())}
	rules := []Rule{
		{Name: "steady", Window: WindowMinute, Limit: 4, Hits: 1},
		{Name: "burst", Window: WindowSecond, Limit: 1, Hits: 1},
	}

	const attempts = 12
	var wg sync.WaitGroup
	type outcome struct {
		decision Decision
		err      error
	}
	outcomes := make(chan outcome, attempts)
	for i := range attempts {
		engine := first
		if i%2 == 1 {
			engine = second
		}

		wg.Go(func() {
			decision, err := engine.AllowRequests(ctx, subject, rules)
			outcomes <- outcome{decision: decision, err: err}
		})
	}

	wg.Wait()
	close(outcomes)

	admitted := 0
	for got := range outcomes {
		if got.err != nil {
			t.Fatal(got.err)
		}

		if got.decision.Results[0].Allowed {
			admitted++
		} else if got.decision.RetryAfter <= 0 || got.decision.FirstDeniedRule != "steady" {
			t.Errorf("decision = %+v, want first rule denied with a positive retry time", got.decision)
		}
	}

	if admitted != 4 {
		t.Errorf("minute rule allowed %d calls across both clients, want 4", admitted)
	}
}

func newIntegrationEngine(t *testing.T, ctx context.Context, config redisclient.Config) *Engine {
	t.Helper()

	client, err := redisclient.New(config)
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() {
		if err := client.Close(); err != nil {
			t.Error(err)
		}
	})

	if err := client.Ping(ctx).Err(); err != nil {
		t.Fatal(err)
	}

	return New(client)
}
