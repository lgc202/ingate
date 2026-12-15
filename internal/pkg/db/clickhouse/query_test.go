package clickhouse

import (
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/huandu/go-sqlbuilder"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lgc202/ingate/internal/pkg/accesslog"
	alsv1 "github.com/lgc202/ingate/internal/pkg/rpc/gen/als/v1"
)

func TestDetailMatchCondition(t *testing.T) {
	for _, tt := range []struct {
		name     string
		query    accesslog.Query
		wantSQL  string
		wantArgs []any
	}{
		{
			name:     "no detail filter",
			query:    accesslog.Query{Namespace: "team-a"},
			wantSQL:  "",
			wantArgs: nil,
		},
		{
			name:     "consumer only matches model and MCP",
			query:    accesslog.Query{ConsumerName: "client-a"},
			wantSQL:  "WHERE (event_type IN (?, ?) AND consumer_name = ?)",
			wantArgs: []any{"model_log", "mcp_log", "client-a"},
		},
		{
			name:     "model filters",
			query:    accesslog.Query{ModelOnly: true, RequestedModel: "coding", UpstreamModel: "code-v2"},
			wantSQL:  "WHERE (event_type = ? AND requested_model = ? AND upstream_model = ?)",
			wantArgs: []any{"model_log", "coding", "code-v2"},
		},
		{
			name:     "MCP filters",
			query:    accesslog.Query{MCPOnly: true, ConsumerName: "client-a", MCPMethod: "tools/call", MCPName: "get_weather"},
			wantSQL:  "WHERE (event_type = ? AND consumer_name = ? AND mcp_method = ? AND mcp_name = ?)",
			wantArgs: []any{"mcp_log", "client-a", "tools/call", "get_weather"},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			sb := sqlbuilder.ClickHouse.NewSelectBuilder()
			cond := detailMatchCondition(sb, tt.query)
			if tt.wantSQL == "" {
				if cond != "" {
					t.Fatalf("detailMatchCondition() = %q, want empty", cond)
				}

				return
			}

			sb.Select("1").From("access_log_events").Where(cond)
			gotSQL, gotArgs := sb.Build()
			wantFull := "SELECT 1 FROM access_log_events " + tt.wantSQL
			if gotSQL != wantFull {
				t.Errorf("SQL = %q, want %q", gotSQL, wantFull)
			}

			if diff := cmp.Diff(tt.wantArgs, gotArgs); diff != "" {
				t.Errorf("args mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

func TestBuildStatsQueryDefaultsDayTimeZone(t *testing.T) {
	base := accesslog.StatsQuery{
		Namespace:   "team-a",
		StartTime:   time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
		EndTime:     time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC),
		Granularity: "day",
	}

	_, args, err := buildStatsQuery(base)
	if err != nil {
		t.Fatalf("buildStatsQuery(default zone) error = %v", err)
	}

	if len(args) < 2 || args[0] != "UTC" || args[1] != "UTC" {
		t.Errorf("buildStatsQuery(default zone) args = %#v, want leading UTC timezone args", args)
	}

	base.TimeZone = "Asia/Shanghai"
	_, args, err = buildStatsQuery(base)
	if err != nil {
		t.Fatalf("buildStatsQuery(Asia/Shanghai) error = %v", err)
	}

	if len(args) < 2 || args[0] != "Asia/Shanghai" || args[1] != "Asia/Shanghai" {
		t.Errorf("buildStatsQuery(Asia/Shanghai) args = %#v, want leading Asia/Shanghai timezone args", args)
	}

	base.Granularity = ""
	stmt, _, err := buildStatsQuery(base)
	if err != nil {
		t.Fatalf("buildStatsQuery(default granularity) error = %v", err)
	}

	if !strings.Contains(stmt, "minute_start AS bucket_start") {
		t.Errorf("buildStatsQuery(default granularity) sql = %q, want minute_start bucket", stmt)
	}

	base.Granularity = "week"
	if _, _, err := buildStatsQuery(base); err == nil {
		t.Error("buildStatsQuery(week) error = nil, want unsupported granularity error")
	}
}

func TestBuildUsageQueriesRejectUnsupportedGroupBy(t *testing.T) {
	if _, _, err := buildModelUsageQuery(accesslog.ModelUsageQuery{GroupBy: "bad; DROP TABLE"}); err == nil {
		t.Error("buildModelUsageQuery(invalid group) error = nil, want error")
	}

	if _, _, err := buildMCPUsageQuery(accesslog.MCPUsageQuery{GroupBy: "bad; DROP TABLE"}); err == nil {
		t.Error("buildMCPUsageQuery(invalid group) error = nil, want error")
	}
}

func TestBuildListQueryPreservesMillisecondBounds(t *testing.T) {
	start := time.Date(2026, 12, 15, 0, 0, 0, int(time.Millisecond+time.Nanosecond), time.UTC)
	end := time.Date(2026, 12, 15, 0, 0, 0, int(3*time.Millisecond), time.UTC)
	before := time.Date(2026, 12, 15, 0, 0, 0, int(1500*time.Microsecond), time.UTC)

	stmt, args := buildListQuery(accesslog.Query{
		Namespace:       "team-a",
		StartTime:       start,
		EndTime:         end,
		BeforeTime:      before,
		BeforeRequestID: "12345678-1234-1234-1234-1234567890ab",
		Limit:           10,
	})
	if !strings.Contains(stmt, "fromUnixTimestamp64Milli(?, 'UTC')") {
		t.Errorf("buildListQuery() sql missing millisecond conversion: %s", stmt)
	}

	wantStartMS := ceilMillisecond(start).UnixMilli()
	wantEndMS := ceilMillisecond(end).UnixMilli()
	wantBeforeMS := before.UnixMilli()
	var sawStart, sawEnd, sawBefore bool
	for _, arg := range args {
		if v, ok := arg.(int64); ok {
			switch v {
			case wantStartMS:
				sawStart = true
			case wantEndMS:
				sawEnd = true
			case wantBeforeMS:
				sawBefore = true
			}
		}
	}

	if !sawStart || !sawEnd || !sawBefore {
		t.Errorf("buildListQuery() args = %#v, want start=%d end=%d before=%d", args, wantStartMS, wantEndMS, wantBeforeMS)
	}
}

func TestReaderListValidatesCursor(t *testing.T) {
	reader := NewReader(nil)
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	tests := []struct {
		name    string
		query   accesslog.Query
		wantErr string
	}{
		{
			name:    "mutually exclusive model and MCP filters",
			query:   accesslog.Query{Namespace: "team-a", ModelOnly: true, MCPOnly: true},
			wantErr: "model and MCP filters are mutually exclusive",
		},
		{
			name:    "before time without request id",
			query:   accesslog.Query{Namespace: "team-a", BeforeTime: now},
			wantErr: "before_time requires a valid before_request_id",
		},
		{
			name:    "before time with invalid request id",
			query:   accesslog.Query{Namespace: "team-a", BeforeTime: now, BeforeRequestID: "not-a-uuid"},
			wantErr: "before_time requires a valid before_request_id",
		},
		{
			name:    "before request id without time",
			query:   accesslog.Query{Namespace: "team-a", BeforeRequestID: "12345678-1234-1234-1234-1234567890ab"},
			wantErr: "before_request_id requires before_time",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := reader.List(t.Context(), tt.query); err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("List(%s) error = %v, want %q", tt.name, err, tt.wantErr)
			}
		})
	}
}

func TestEventRowFromProto(t *testing.T) {
	started := time.Date(2026, 12, 14, 10, 0, 0, 123_000_000, time.UTC)
	inputTokens := uint64(42)
	outputTokens := uint64(18)

	row := eventRowFromProto(&alsv1.AccessEvent{
		Namespace: "team-a",
		RequestId: "11111111-1111-1111-1111-111111111111",
		StartTime: timestamppb.New(started),
		Payload: &alsv1.AccessEvent_ModelLog{
			ModelLog: &alsv1.ModelAccessLog{
				RouteName:      "models",
				ConsumerName:   "client-a",
				BackendName:    "deepseek",
				RequestedModel: "coding",
				UpstreamModel:  "deepseek-reasoner",
				InputTokens:    &inputTokens,
				OutputTokens:   &outputTokens,
				Fallback:       true,
				AttemptCount:   2,
			},
		},
	})

	want := eventRow{
		Namespace:      "team-a",
		RequestID:      "11111111-1111-1111-1111-111111111111",
		StartTime:      started,
		EventType:      "model_log",
		RouteName:      "models",
		ConsumerName:   "client-a",
		BackendName:    "deepseek",
		RequestedModel: "coding",
		UpstreamModel:  "deepseek-reasoner",
		InputTokens:    &inputTokens,
		OutputTokens:   &outputTokens,
		Fallback:       true,
		AttemptCount:   2,
	}
	if diff := cmp.Diff(want, row); diff != "" {
		t.Errorf("eventRowFromProto(model_log) mismatch (-want +got):\n%s", diff)
	}
}
