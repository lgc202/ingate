package clickhouse

import (
	"context"
	"fmt"

	"github.com/huandu/go-sqlbuilder"

	"github.com/lgc202/ingate/internal/pkg/accesslog"
)

type modelUsageRow struct {
	Key          string  `ch:"group_key"`
	InputTokens  *uint64 `ch:"input_tokens"`
	OutputTokens *uint64 `ch:"output_tokens"`
}

// ModelUsage 读取已上报总 Token 最多的 20 个分组。
func (r *Reader) ModelUsage(ctx context.Context, query accesslog.ModelUsageQuery) ([]accesslog.ModelUsageGroup, error) {
	statement, args, err := buildModelUsageQuery(query)
	if err != nil {
		return nil, err
	}

	rows, err := selectRows[modelUsageRow](ctx, r.conn, statement, args, "model usage")
	if err != nil {
		return nil, err
	}

	groups := make([]accesslog.ModelUsageGroup, len(rows))
	for i, row := range rows {
		groups[i] = accesslog.ModelUsageGroup{
			Key:          row.Key,
			InputTokens:  row.InputTokens,
			OutputTokens: row.OutputTokens,
		}
	}

	return groups, nil
}

func buildModelUsageQuery(query accesslog.ModelUsageQuery) (string, []any, error) {
	switch query.GroupBy {
	case "requested_model", "upstream_model", "consumer_name":
	default:
		return "", nil, fmt.Errorf("unsupported model usage group %q", query.GroupBy)
	}

	sb := sqlbuilder.ClickHouse.NewSelectBuilder()
	sb.Select(
		query.GroupBy+" AS group_key",
		"if(sum(input_tokens_count) = 0, NULL, sum(input_tokens_sum)) AS input_tokens",
		"if(sum(output_tokens_count) = 0, NULL, sum(output_tokens_sum)) AS output_tokens",
	).From("model_usage_minute_stats")
	applyStatsTimeRange(sb, query.Namespace, query.StartTime, query.EndTime)
	sb.GroupBy("group_key")
	sb.OrderBy("sum(input_tokens_sum) + sum(output_tokens_sum) DESC", "group_key ASC")
	sb.Limit(20)

	statement, args := sb.Build()

	return statement, args, nil
}
