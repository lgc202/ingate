package clickhouse

import (
	"context"
	"errors"
	"fmt"

	"github.com/ClickHouse/clickhouse-go/v2"

	"github.com/lgc202/ingate/internal/pkg/accesslog"
)

// MCPUsageStats 读取 MCP 预聚合统计的时间桶，合并尚未后台合并的部分行。
func (r *Reader) MCPUsageStats(ctx context.Context, query accesslog.StatsQuery) (buckets []accesslog.MCPUsageBucket, readErr error) {
	bucket, parameters, err := statsBucketQuery(query)
	if err != nil {
		return nil, err
	}

	ctx = clickhouse.Context(ctx, clickhouse.WithParameters(parameters))
	rows, err := r.conn.Query(ctx, `SELECT `+bucket+` AS bucket_start,
		sum(request_count), sum(error_count), sum(interrupted_count)
		FROM mcp_usage_minute_stats
		WHERE namespace = {namespace:String} AND minute_start >= {start:DateTime64(3, 'UTC')}
			AND minute_start < {end:DateTime64(3, 'UTC')}
		GROUP BY bucket_start ORDER BY bucket_start`)
	if err != nil {
		return nil, fmt.Errorf("query MCP usage stats: %w", err)
	}

	defer func() {
		if err := rows.Close(); err != nil {
			readErr = errors.Join(readErr, fmt.Errorf("close MCP usage stats results: %w", err))
		}
	}()

	for rows.Next() {
		var result accesslog.MCPUsageBucket
		value := &result.Stats
		if err := rows.Scan(&result.StartTime, &value.Requests, &value.Errors, &value.Interrupted); err != nil {
			return nil, fmt.Errorf("scan MCP usage stats: %w", err)
		}

		buckets = append(buckets, result)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read MCP usage stats: %w", err)
	}

	return buckets, nil
}

// MCPUsage 读取调用次数最多的 20 个 MCP 分组。
func (r *Reader) MCPUsage(ctx context.Context, query accesslog.MCPUsageQuery) (groups []accesslog.MCPUsageGroup, readErr error) {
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
	ctx = clickhouse.Context(ctx, clickhouse.WithParameters(parameters))
	rows, err := r.conn.Query(ctx, `SELECT {group_by:Identifier} AS group_key,
		sum(request_count), sum(error_count), sum(interrupted_count)
		FROM mcp_usage_minute_stats
		WHERE namespace = {namespace:String} AND minute_start >= {start:DateTime64(3, 'UTC')}
			AND minute_start < {end:DateTime64(3, 'UTC')}
		GROUP BY group_key
		ORDER BY sum(request_count) DESC, group_key ASC
		LIMIT 20`)
	if err != nil {
		return nil, fmt.Errorf("query MCP usage: %w", err)
	}

	defer func() {
		if err := rows.Close(); err != nil {
			readErr = errors.Join(readErr, fmt.Errorf("close MCP usage results: %w", err))
		}
	}()

	for rows.Next() {
		var group accesslog.MCPUsageGroup
		if err := rows.Scan(&group.Key, &group.Requests, &group.Errors, &group.Interrupted); err != nil {
			return nil, fmt.Errorf("scan MCP usage: %w", err)
		}

		groups = append(groups, group)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read MCP usage: %w", err)
	}

	return groups, nil
}
