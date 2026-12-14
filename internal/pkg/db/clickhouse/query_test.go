package clickhouse

import (
	"strings"
	"testing"
	"time"

	"github.com/ClickHouse/clickhouse-go/v2"
	"github.com/google/go-cmp/cmp"

	"github.com/lgc202/ingate/internal/pkg/accesslog"
)

func TestDetailConditions(t *testing.T) {
	for _, tt := range []struct {
		name       string
		query      accesslog.Query
		wantClause string
		wantParams clickhouse.Parameters
	}{
		{
			name:       "no detail filter",
			query:      accesslog.Query{Namespace: "team-a"},
			wantClause: "",
			wantParams: clickhouse.Parameters{},
		},
		{
			name:       "consumer only matches model and MCP",
			query:      accesslog.Query{ConsumerName: "client-a"},
			wantClause: "event_type IN ('model_log', 'mcp_log') AND consumer_name = {caller:String}",
			wantParams: clickhouse.Parameters{"caller": "client-a"},
		},
		{
			name:       "model filters",
			query:      accesslog.Query{ModelOnly: true, RequestedModel: "coding", UpstreamModel: "code-v2"},
			wantClause: "event_type = 'model_log' AND requested_model = {requested_model:String} AND upstream_model = {upstream_model:String}",
			wantParams: clickhouse.Parameters{"requested_model": "coding", "upstream_model": "code-v2"},
		},
		{
			name:       "MCP filters",
			query:      accesslog.Query{MCPOnly: true, ConsumerName: "client-a", MCPMethod: "tools/call", MCPName: "get_weather"},
			wantClause: "event_type = 'mcp_log' AND consumer_name = {caller:String} AND mcp_method = {mcp_method:String} AND mcp_name = {mcp_name:String}",
			wantParams: clickhouse.Parameters{"caller": "client-a", "mcp_method": "tools/call", "mcp_name": "get_weather"},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			params := clickhouse.Parameters{}
			got := detailConditions(tt.query, params)
			if got != tt.wantClause {
				t.Errorf("detailConditions() = %q, want %q", got, tt.wantClause)
			}

			if diff := cmp.Diff(tt.wantParams, params); diff != "" {
				t.Errorf("detailConditions() params mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

func TestStatsBucketQueryDefaultsDayTimeZone(t *testing.T) {
	base := accesslog.StatsQuery{
		Namespace:   "team-a",
		StartTime:   time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
		EndTime:     time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC),
		Granularity: "day",
	}

	_, params, err := statsBucketQuery(base)
	if err != nil {
		t.Fatalf("statsBucketQuery(default zone) error = %v", err)
	}

	if params["zone"] != "UTC" {
		t.Errorf("statsBucketQuery(default zone) zone = %q, want UTC", params["zone"])
	}

	base.TimeZone = "Asia/Shanghai"
	_, params, err = statsBucketQuery(base)
	if err != nil {
		t.Fatalf("statsBucketQuery(Asia/Shanghai) error = %v", err)
	}

	if params["zone"] != "Asia/Shanghai" {
		t.Errorf("statsBucketQuery(Asia/Shanghai) zone = %q, want Asia/Shanghai", params["zone"])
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
