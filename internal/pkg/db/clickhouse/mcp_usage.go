package clickhouse

import (
	"context"
	"fmt"
	"time"

	"github.com/huandu/go-sqlbuilder"

	"github.com/lgc202/ingate/internal/pkg/accesslog"
)

type mcpUsageStatsRow struct {
	StartTime   time.Time `ch:"bucket_start"`
	Requests    uint64    `ch:"request_count"`
	Errors      uint64    `ch:"error_count"`
	Interrupted uint64    `ch:"interrupted_count"`
}

type mcpUsageRow struct {
	Key         string `ch:"group_key"`
	Requests    uint64 `ch:"request_count"`
	Errors      uint64 `ch:"error_count"`
	Interrupted uint64 `ch:"interrupted_count"`
}

// MCPUsageStats 读取 MCP 预聚合统计的时间桶，合并尚未后台合并的部分行。
func (r *Reader) MCPUsageStats(ctx context.Context, query accesslog.StatsQuery) ([]accesslog.MCPUsageBucket, error) {
	statement, args, err := buildMCPUsageStatsQuery(query)
	if err != nil {
		return nil, err
	}

	rows, err := selectRows[mcpUsageStatsRow](ctx, r.conn, statement, args, "MCP usage stats")
	if err != nil {
		return nil, err
	}

	buckets := make([]accesslog.MCPUsageBucket, len(rows))
	for i, row := range rows {
		buckets[i] = accesslog.MCPUsageBucket{
			StartTime: row.StartTime,
			Stats: accesslog.MCPUsageStats{
				Requests:    row.Requests,
				Errors:      row.Errors,
				Interrupted: row.Interrupted,
			},
		}
	}

	return buckets, nil
}

// MCPUsage 读取调用次数最多的 20 个 MCP 分组。
func (r *Reader) MCPUsage(ctx context.Context, query accesslog.MCPUsageQuery) ([]accesslog.MCPUsageGroup, error) {
	statement, args, err := buildMCPUsageQuery(query)
	if err != nil {
		return nil, err
	}

	rows, err := selectRows[mcpUsageRow](ctx, r.conn, statement, args, "MCP usage")
	if err != nil {
		return nil, err
	}

	groups := make([]accesslog.MCPUsageGroup, len(rows))
	for i, row := range rows {
		groups[i] = accesslog.MCPUsageGroup{
			Key:         row.Key,
			Requests:    row.Requests,
			Errors:      row.Errors,
			Interrupted: row.Interrupted,
		}
	}

	return groups, nil
}

func buildMCPUsageStatsQuery(query accesslog.StatsQuery) (string, []any, error) {
	sb := sqlbuilder.ClickHouse.NewSelectBuilder()
	bucketExpr, err := statsBucketExpr(sb, query)
	if err != nil {
		return "", nil, err
	}

	sb.Select(
		bucketExpr+" AS bucket_start",
		"sum(request_count) AS request_count",
		"sum(error_count) AS error_count",
		"sum(interrupted_count) AS interrupted_count",
	).From("mcp_usage_minute_stats")
	applyStatsTimeRange(sb, query.Namespace, query.StartTime, query.EndTime)
	sb.GroupBy("bucket_start").OrderBy("bucket_start")

	statement, args := sb.Build()

	return statement, args, nil
}

func buildMCPUsageQuery(query accesslog.MCPUsageQuery) (string, []any, error) {
	switch query.GroupBy {
	case "mcp_method", "mcp_name", "consumer_name":
	default:
		return "", nil, fmt.Errorf("unsupported MCP usage group %q", query.GroupBy)
	}

	sb := sqlbuilder.ClickHouse.NewSelectBuilder()
	sb.Select(
		query.GroupBy+" AS group_key",
		"sum(request_count) AS request_count",
		"sum(error_count) AS error_count",
		"sum(interrupted_count) AS interrupted_count",
	).From("mcp_usage_minute_stats")
	applyStatsTimeRange(sb, query.Namespace, query.StartTime, query.EndTime)
	sb.GroupBy("group_key")
	sb.OrderBy("request_count DESC", "group_key ASC")
	sb.Limit(20)

	statement, args := sb.Build()

	return statement, args, nil
}
