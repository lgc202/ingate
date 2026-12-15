package clickhouse

import (
	"cmp"
	"context"
	"fmt"
	"time"

	"github.com/huandu/go-sqlbuilder"

	"github.com/lgc202/ingate/internal/pkg/accesslog"
)

type statsRow struct {
	StartTime     time.Time `ch:"bucket_start"`
	Requests      uint64    `ch:"request_count"`
	Responses4xx  uint64    `ch:"response_4xx_count"`
	Responses5xx  uint64    `ch:"response_5xx_count"`
	DurationMS    uint64    `ch:"duration_ms_sum"`
	InputTokens   uint64    `ch:"input_tokens_sum"`
	InputSamples  uint64    `ch:"input_tokens_count"`
	OutputTokens  uint64    `ch:"output_tokens_sum"`
	OutputSamples uint64    `ch:"output_tokens_count"`
}

// Stats 读取预聚合结果，合并尚未后台合并的部分行。
func (r *Reader) Stats(ctx context.Context, query accesslog.StatsQuery) ([]accesslog.StatsBucket, error) {
	statement, args, err := buildStatsQuery(query)
	if err != nil {
		return nil, err
	}

	rows, err := selectRows[statsRow](ctx, r.conn, statement, args, "access log stats")
	if err != nil {
		return nil, err
	}

	buckets := make([]accesslog.StatsBucket, len(rows))
	for i, row := range rows {
		buckets[i] = accesslog.StatsBucket{
			StartTime: row.StartTime,
			Stats: accesslog.Stats{
				Requests:      row.Requests,
				Responses4xx:  row.Responses4xx,
				Responses5xx:  row.Responses5xx,
				DurationMS:    row.DurationMS,
				InputTokens:   row.InputTokens,
				InputSamples:  row.InputSamples,
				OutputTokens:  row.OutputTokens,
				OutputSamples: row.OutputSamples,
			},
		}
	}

	return buckets, nil
}

func buildStatsQuery(query accesslog.StatsQuery) (string, []any, error) {
	sb := sqlbuilder.ClickHouse.NewSelectBuilder()
	bucketExpr, err := statsBucketExpr(sb, query)
	if err != nil {
		return "", nil, err
	}

	sb.Select(
		bucketExpr+" AS bucket_start",
		"sum(request_count) AS request_count",
		"sum(response_4xx_count) AS response_4xx_count",
		"sum(response_5xx_count) AS response_5xx_count",
		"sum(duration_ms_sum) AS duration_ms_sum",
		"sum(input_tokens_sum) AS input_tokens_sum",
		"sum(input_tokens_count) AS input_tokens_count",
		"sum(output_tokens_sum) AS output_tokens_sum",
		"sum(output_tokens_count) AS output_tokens_count",
	).From("access_log_minute_stats")
	applyStatsTimeRange(sb, query.Namespace, query.StartTime, query.EndTime)
	sb.GroupBy("bucket_start").OrderBy("bucket_start")

	statement, args := sb.Build()

	return statement, args, nil
}

func statsBucketExpr(sb *sqlbuilder.SelectBuilder, query accesslog.StatsQuery) (string, error) {
	switch query.Granularity {
	case "", "minute":
		return "minute_start", nil
	case "hour":
		return "toStartOfHour(minute_start)", nil
	case "day":
		zone := cmp.Or(query.TimeZone, "UTC")
		return "toDateTime(toStartOfDay(minute_start, " + sb.Var(zone) + "), " + sb.Var(zone) + ")", nil
	default:
		return "", fmt.Errorf("unsupported stats granularity %q", query.Granularity)
	}
}

func applyStatsTimeRange(sb *sqlbuilder.SelectBuilder, namespace string, start, end time.Time) {
	sb.Where(
		sb.Equal("namespace", namespace),
		sb.GreaterEqualThan("minute_start", start.UTC()),
		sb.LessThan("minute_start", end.UTC()),
	)
}
