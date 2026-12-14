//go:build integration

package ratelimit

import (
	"context"
	"fmt"
	"os"
	"sync"
	"testing"
	"time"

	"google.golang.org/protobuf/encoding/protojson"

	pkgconf "github.com/lgc202/ingate/internal/pkg/conf"
	redisclient "github.com/lgc202/ingate/internal/pkg/redis"
)

// INGATE_REDIS_TEST_CONFIG 使用 pkgconf.Redis 的 ProtoJSON，指向专用的 Redis 环境。
func TestRedisGCRAIntegration(t *testing.T) {
	raw := os.Getenv("INGATE_REDIS_TEST_CONFIG")
	if raw == "" {
		t.Skip("set INGATE_REDIS_TEST_CONFIG to test a dedicated Redis deployment")
	}

	config := &pkgconf.Redis{}
	if err := protojson.Unmarshal([]byte(raw), config); err != nil {
		t.Fatal("invalid INGATE_REDIS_TEST_CONFIG JSON")
	}

	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()

	first := newIntegrationLimiter(t, ctx, config)
	second := newIntegrationLimiter(t, ctx, config)
	target := subject{scope: scopeHTTPRoute, namespace: "integration", id: fmt.Sprintf("route-%d", time.Now().UnixNano())}
	rules := []rule{
		{name: "steady", window: windowMinute, limit: 4, hits: 1},
		{name: "burst", window: windowSecond, limit: 1, hits: 1},
	}

	const attempts = 12
	var wg sync.WaitGroup
	type outcome struct {
		decision decision
		err      error
	}
	outcomes := make(chan outcome, attempts)
	for i := range attempts {
		limiter := first
		if i%2 == 1 {
			limiter = second
		}

		wg.Go(func() {
			result, err := limiter.allowRequests(ctx, target, rules)
			outcomes <- outcome{decision: result, err: err}
		})
	}

	wg.Wait()
	close(outcomes)

	admitted := 0
	for got := range outcomes {
		if got.err != nil {
			t.Fatal(got.err)
		}

		if got.decision.results[0].allowed {
			admitted++
		} else if got.decision.retryAfter <= 0 {
			t.Errorf("decision = %+v, want first rule denied with a positive retry time", got.decision)
		}
	}

	if admitted != 4 {
		t.Errorf("minute rule allowed %d calls across both clients, want 4", admitted)
	}
}

func newIntegrationLimiter(t *testing.T, ctx context.Context, config *pkgconf.Redis) *rateLimiter {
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

	return newRateLimiter(client)
}
