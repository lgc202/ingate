package clickhouse

import (
	"testing"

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
