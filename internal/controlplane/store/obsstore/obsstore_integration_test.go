//go:build integration

package obsstore_test

import (
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lgc202/ingate/internal/controlplane/store/obsstore"
	"github.com/lgc202/ingate/internal/pkg/accesslog"
	chdb "github.com/lgc202/ingate/internal/pkg/db/clickhouse"
	alsv1 "github.com/lgc202/ingate/internal/pkg/rpc/gen/als/v1"
)

func TestClickHouseWriteAndReadRoundTrip(t *testing.T) {
	addr := os.Getenv("INGATE_CLICKHOUSE_TEST_ADDR")
	if addr == "" {
		t.Skip("set INGATE_CLICKHOUSE_TEST_ADDR to a disposable ClickHouse instance")
	}

	cfg := chdb.Config{
		Addresses: []string{addr},
		Database:  "ingate",
		Username:  os.Getenv("INGATE_CLICKHOUSE_TEST_USER"),
		Password:  os.Getenv("INGATE_CLICKHOUSE_TEST_PASSWORD"),
	}
	if cfg.Username == "" {
		cfg.Username = "ingate_setup"
	}

	if err := chdb.Migrate(t.Context(), cfg); err != nil {
		t.Fatalf("Migrate() error = %v", err)
	}

	conn, err := chdb.Open(cfg)
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}

	t.Cleanup(func() {
		if closeErr := conn.Close(); closeErr != nil {
			t.Errorf("Close() error = %v", closeErr)
		}
	})

	namespace := "it-" + uuid.NewString()[:8]
	now := time.Now().UTC().Truncate(time.Minute)
	t1 := now.Add(10*time.Second + 125*time.Millisecond)
	t2 := now.Add(20*time.Second + 250*time.Millisecond)
	t3 := now.Add(30*time.Second + 375*time.Millisecond)
	reqModel := uuid.NewString()
	reqMCP := uuid.NewString()
	reqHTTP := uuid.NewString()
	inTokens := uint64(120)
	outTokens := uint64(45)

	events := []*alsv1.AccessEvent{
		{
			Namespace: namespace, RequestId: reqModel, StartTime: timestamppb.New(t1),
			Payload: &alsv1.AccessEvent_AccessLog{AccessLog: &alsv1.HTTPAccessLog{
				Method: "POST", Path: "/v1/chat/completions", StatusCode: 200, DurationMs: 210, RouteName: "models",
			}},
		},
		{
			Namespace: namespace, RequestId: reqModel, StartTime: timestamppb.New(t1),
			Payload: &alsv1.AccessEvent_ModelLog{ModelLog: &alsv1.ModelAccessLog{
				RouteName: "models", ConsumerName: "client-a", BackendName: "deepseek",
				RequestedModel: "coding-best", UpstreamModel: "deepseek-reasoner",
				InputTokens: &inTokens, OutputTokens: &outTokens,
				Fallback: true, AttemptCount: 2,
			}},
		},
		{
			Namespace: namespace, RequestId: reqMCP, StartTime: timestamppb.New(t2),
			Payload: &alsv1.AccessEvent_AccessLog{AccessLog: &alsv1.HTTPAccessLog{
				Method: "POST", Path: "/mcp", StatusCode: 200, DurationMs: 55, RouteName: "tools",
			}},
		},
		{
			Namespace: namespace, RequestId: reqMCP, StartTime: timestamppb.New(t2),
			Payload: &alsv1.AccessEvent_McpLog{McpLog: &alsv1.MCPAccessLog{
				RouteName: "tools", ConsumerName: "client-a", BackendName: "search-svc",
				StatusCode: 200, McpMethod: "tools/call", McpName: "search_docs",
			}},
		},
		{
			Namespace: namespace, RequestId: reqHTTP, StartTime: timestamppb.New(t3),
			Payload: &alsv1.AccessEvent_AccessLog{AccessLog: &alsv1.HTTPAccessLog{
				Method: "GET", Path: "/api/orders", StatusCode: 429, DurationMs: 5,
				RouteName: "orders", ResponseDetail: "request_rate_limited", RateLimitRule: "rps",
			}},
		},
	}

	if err := chdb.WriteEvents(t.Context(), conn, events); err != nil {
		t.Fatalf("WriteEvents() error = %v", err)
	}

	store := obsstore.New(conn)

	// 1. 列表与游标分页。
	page1, err := store.List(t.Context(), accesslog.Query{Namespace: namespace, Limit: 2})
	if err != nil {
		t.Fatalf("List(page1) error = %v", err)
	}

	if len(page1) != 2 || page1[0].Entry.RequestID != reqHTTP || page1[1].Entry.RequestID != reqMCP {
		t.Fatalf("List(page1) = %+v, want [reqHTTP, reqMCP]", page1)
	}

	if page1[0].Entry.RateLimitRule != "rps" {
		t.Errorf("page1[0].RateLimitRule = %q, want rps", page1[0].Entry.RateLimitRule)
	}

	page2, err := store.List(t.Context(), accesslog.Query{
		Namespace:       namespace,
		BeforeTime:      page1[1].Entry.StartTime,
		BeforeRequestID: page1[1].Entry.RequestID,
		Limit:           2,
	})
	if err != nil {
		t.Fatalf("List(page2) error = %v", err)
	}

	if len(page2) != 1 || page2[0].Entry.RequestID != reqModel || page2[0].Model == nil {
		t.Fatalf("List(page2) = %+v, want [reqModel with Model]", page2)
	}

	if !page2[0].Model.Fallback || page2[0].Model.AttemptCount != 2 ||
		page2[0].Model.InputTokens == nil || *page2[0].Model.InputTokens != 120 {
		t.Errorf("model detail = %+v, want fallback=true attempts=2 input=120", page2[0].Model)
	}

	// 2. 详情筛选与不匹配筛选。
	modelList, err := store.List(t.Context(), accesslog.Query{
		Namespace: namespace, ModelOnly: true, RequestedModel: "coding-best", Limit: 10,
	})
	if err != nil || len(modelList) != 1 || modelList[0].Entry.RequestID != reqModel {
		t.Fatalf("List(model filter) = (%+v, %v), want [reqModel]", modelList, err)
	}

	mcpList, err := store.List(t.Context(), accesslog.Query{
		Namespace: namespace, MCPOnly: true, MCPMethod: "tools/call", MCPName: "search_docs", Limit: 10,
	})
	if err != nil || len(mcpList) != 1 || mcpList[0].Entry.RequestID != reqMCP {
		t.Fatalf("List(MCP filter) = (%+v, %v), want [reqMCP]", mcpList, err)
	}

	consumerList, err := store.List(t.Context(), accesslog.Query{
		Namespace: namespace, ConsumerName: "client-a", Limit: 10,
	})
	if err != nil || len(consumerList) != 2 {
		t.Fatalf("List(consumer filter) = (%d rows, %v), want 2 (model + MCP)", len(consumerList), err)
	}

	emptyList, err := store.List(t.Context(), accesslog.Query{
		Namespace: namespace, StatusCode: 500, Limit: 10,
	})
	if err != nil || len(emptyList) != 0 {
		t.Fatalf("List(status=500 mismatch) = (%+v, %v), want empty", emptyList, err)
	}

	// 3. 统计与用量分组（覆盖 minute / hour / day 粒度）。
	statsStart, statsEnd := now.Add(-time.Minute), now.Add(2*time.Minute)
	for _, gran := range []string{"minute", "hour", "day"} {
		buckets, err := store.Stats(t.Context(), accesslog.StatsQuery{
			Namespace: namespace, StartTime: statsStart, EndTime: statsEnd,
			Granularity: gran, TimeZone: "Asia/Shanghai",
		})
		if err != nil || len(buckets) != 1 || buckets[0].Stats.Requests != 3 || buckets[0].Stats.InputTokens != 120 {
			t.Errorf("Stats(%s) = (%+v, %v), want 1 bucket with 3 requests and 120 input tokens", gran, buckets, err)
		}

		mcpBuckets, err := store.MCPUsageStats(t.Context(), accesslog.StatsQuery{
			Namespace: namespace, StartTime: statsStart, EndTime: statsEnd,
			Granularity: gran, TimeZone: "Asia/Shanghai",
		})
		if err != nil || len(mcpBuckets) != 1 || mcpBuckets[0].Stats.Requests != 1 {
			t.Errorf("MCPUsageStats(%s) = (%+v, %v), want 1 bucket with 1 MCP request", gran, mcpBuckets, err)
		}
	}

	modelUsage, err := store.ModelUsage(t.Context(), accesslog.ModelUsageQuery{
		Namespace: namespace, StartTime: statsStart, EndTime: statsEnd, GroupBy: "requested_model",
	})
	if err != nil || len(modelUsage) != 1 || modelUsage[0].Key != "coding-best" || *modelUsage[0].InputTokens != 120 {
		t.Errorf("ModelUsage() = (%+v, %v), want [coding-best 120]", modelUsage, err)
	}

	mcpUsage, err := store.MCPUsage(t.Context(), accesslog.MCPUsageQuery{
		Namespace: namespace, StartTime: statsStart, EndTime: statsEnd, GroupBy: "mcp_name",
	})
	if err != nil || len(mcpUsage) != 1 || mcpUsage[0].Key != "search_docs" || mcpUsage[0].Requests != 1 {
		t.Errorf("MCPUsage() = (%+v, %v), want [search_docs 1]", mcpUsage, err)
	}
}
