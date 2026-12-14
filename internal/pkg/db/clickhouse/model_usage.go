package clickhouse

import (
	"context"
	"fmt"

	"github.com/ClickHouse/clickhouse-go/v2"
	"github.com/ClickHouse/clickhouse-go/v2/lib/driver"

	"github.com/lgc202/ingate/internal/pkg/accesslog"
)

// ModelUsage 读取已上报总 Token 最多的 20 个分组。
func (r *Reader) ModelUsage(ctx context.Context, query accesslog.ModelUsageQuery) ([]accesslog.ModelUsageGroup, error) {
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
	const statement = `SELECT {group_by:Identifier} AS group_key,
		if(sum(input_tokens_count) = 0, NULL, sum(input_tokens_sum)),
		if(sum(output_tokens_count) = 0, NULL, sum(output_tokens_sum))
		FROM model_usage_minute_stats
		WHERE namespace = {namespace:String} AND minute_start >= {start:DateTime64(3, 'UTC')}
			AND minute_start < {end:DateTime64(3, 'UTC')}
		GROUP BY group_key
		ORDER BY sum(input_tokens_sum) + sum(output_tokens_sum) DESC, group_key ASC
		LIMIT 20`

	return queryRows(ctx, r.conn, parameters, statement, "model usage", func(rows driver.Rows) (accesslog.ModelUsageGroup, error) {
		var group accesslog.ModelUsageGroup
		err := rows.Scan(&group.Key, &group.InputTokens, &group.OutputTokens)

		return group, err
	})
}
