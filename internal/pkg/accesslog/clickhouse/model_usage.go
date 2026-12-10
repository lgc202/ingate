package clickhouse

import (
	"context"
	"errors"
	"fmt"

	"github.com/ClickHouse/clickhouse-go/v2"

	"github.com/lgc202/ingate/internal/pkg/accesslog"
)

// ModelUsage 读取已上报总 Token 最多的 20 个分组。
func (r *Reader) ModelUsage(ctx context.Context, query accesslog.ModelUsageQuery) (groups []accesslog.ModelUsageGroup, readErr error) {
	switch query.GroupBy {
	case "requested_model", "upstream_model", "consumer_name":
	default:
		return nil, fmt.Errorf("unsupported model usage group %q", query.GroupBy)
	}

	parameters := clickhouse.Parameters{
		"namespace": query.Namespace,
		"start":     queryTimestamp(query.StartTime),
		"end":       queryTimestamp(query.EndTime),
		"group_by":  query.GroupBy,
	}
	ctx = clickhouse.Context(ctx, clickhouse.WithParameters(parameters))
	rows, err := r.conn.Query(ctx, `SELECT {group_by:Identifier} AS group_key,
		if(sum(input_tokens_count) = 0, NULL, sum(input_tokens_sum)),
		if(sum(output_tokens_count) = 0, NULL, sum(output_tokens_sum))
		FROM model_usage_minute_stats
		WHERE namespace = {namespace:String} AND minute_start >= {start:DateTime64(3, 'UTC')}
			AND minute_start < {end:DateTime64(3, 'UTC')}
		GROUP BY group_key
		ORDER BY sum(input_tokens_sum) + sum(output_tokens_sum) DESC, group_key ASC
		LIMIT 20`)
	if err != nil {
		return nil, fmt.Errorf("query model usage: %w", err)
	}

	defer func() {
		if err := rows.Close(); err != nil {
			readErr = errors.Join(readErr, fmt.Errorf("close model usage results: %w", err))
		}
	}()

	for rows.Next() {
		var group accesslog.ModelUsageGroup
		if err := rows.Scan(&group.Key, &group.InputTokens, &group.OutputTokens); err != nil {
			return nil, fmt.Errorf("scan model usage: %w", err)
		}

		groups = append(groups, group)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read model usage: %w", err)
	}

	return groups, nil
}
