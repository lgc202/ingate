package clickhouse

import (
	"context"
	"fmt"

	"github.com/ClickHouse/clickhouse-go/v2"
	"github.com/ClickHouse/clickhouse-go/v2/lib/driver"

	"github.com/lgc202/ingate/internal/pkg/accesslog"
)

// MCPUsageStats 读取 MCP 预聚合统计的时间桶，合并尚未后台合并的部分行。
func (r *Reader) MCPUsageStats(ctx context.Context, query accesslog.StatsQuery) ([]accesslog.MCPUsageBucket, error) {
	bucket, parameters, err := statsBucketQuery(query)
	if err != nil {
		return nil, err
	}

	statement := `SELECT ` + bucket + ` AS bucket_start,
		sum(request_count), sum(error_count), sum(interrupted_count)
		FROM mcp_usage_minute_stats
		WHERE namespace = {namespace:String} AND minute_start >= {start:DateTime64(3, 'UTC')}
			AND minute_start < {end:DateTime64(3, 'UTC')}
		GROUP BY bucket_start ORDER BY bucket_start`

	return queryRows(ctx, r.conn, parameters, statement, "MCP usage stats", func(rows driver.Rows) (accesslog.MCPUsageBucket, error) {
		var result accesslog.MCPUsageBucket
		value := &result.Stats
		err := rows.Scan(&result.StartTime, &value.Requests, &value.Errors, &value.Interrupted)

		return result, err
	})
}

// MCPUsage 读取调用次数最多的 20 个 MCP 分组。
func (r *Reader) MCPUsage(ctx context.Context, query accesslog.MCPUsageQuery) ([]accesslog.MCPUsageGroup, error) {
	switch query.GroupBy {
	case "mcp_method", "mcp_name", "consumer_name":
	default:
		return nil, fmt.Errorf("unsupported MCP usage group %q", query.GroupBy)
	}

	parameters := clickhouse.Parameters{
		"namespace": query.Namespace,
		"start":     queryTimestamp(query.StartTime),
		"end":       queryTimestamp(query.EndTime),
		"group_by":  query.GroupBy,
	}
	const statement = `SELECT {group_by:Identifier} AS group_key,
		sum(request_count), sum(error_count), sum(interrupted_count)
		FROM mcp_usage_minute_stats
		WHERE namespace = {namespace:String} AND minute_start >= {start:DateTime64(3, 'UTC')}
			AND minute_start < {end:DateTime64(3, 'UTC')}
		GROUP BY group_key
		ORDER BY sum(request_count) DESC, group_key ASC
		LIMIT 20`

	return queryRows(ctx, r.conn, parameters, statement, "MCP usage", func(rows driver.Rows) (accesslog.MCPUsageGroup, error) {
		var group accesslog.MCPUsageGroup
		err := rows.Scan(&group.Key, &group.Requests, &group.Errors, &group.Interrupted)

		return group, err
	})
}
