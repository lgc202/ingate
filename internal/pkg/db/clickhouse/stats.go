package clickhouse

import (
	"cmp"
	"context"
	"fmt"

	"github.com/ClickHouse/clickhouse-go/v2"
	"github.com/ClickHouse/clickhouse-go/v2/lib/driver"

	"github.com/lgc202/ingate/internal/pkg/accesslog"
)

// Stats 读取预聚合结果，合并尚未后台合并的部分行。
func (r *Reader) Stats(ctx context.Context, query accesslog.StatsQuery) ([]accesslog.StatsBucket, error) {
	bucket, parameters, err := statsBucketQuery(query)
	if err != nil {
		return nil, err
	}

	statement := `SELECT ` + bucket + ` AS bucket_start,
		sum(request_count), sum(response_4xx_count), sum(response_5xx_count), sum(duration_ms_sum),
		sum(input_tokens_sum), sum(input_tokens_count), sum(output_tokens_sum), sum(output_tokens_count)
		FROM access_log_minute_stats
		WHERE namespace = {namespace:String} AND minute_start >= {start:DateTime64(3, 'UTC')}
			AND minute_start < {end:DateTime64(3, 'UTC')}
		GROUP BY bucket_start ORDER BY bucket_start`

	return queryRows(ctx, r.conn, parameters, statement, "access log stats", func(rows driver.Rows) (accesslog.StatsBucket, error) {
		var result accesslog.StatsBucket
		value := &result.Stats
		err := rows.Scan(
			&result.StartTime, &value.Requests, &value.Responses4xx, &value.Responses5xx, &value.DurationMS,
			&value.InputTokens, &value.InputSamples, &value.OutputTokens, &value.OutputSamples,
		)

		return result, err
	})
}

func statsBucketQuery(query accesslog.StatsQuery) (string, clickhouse.Parameters, error) {
	var bucket string
	switch query.Granularity {
	case "minute":
		bucket = "minute_start"
	case "hour":
		bucket = "toStartOfHour(minute_start)"
	case "day":
		bucket = "toDateTime(toStartOfDay(minute_start, {zone:String}), {zone:String})"
	default:
		return "", nil, fmt.Errorf("unsupported stats granularity %q", query.Granularity)
	}

	parameters := clickhouse.Parameters{
		"namespace": query.Namespace,
		"start":     queryTimestamp(query.StartTime),
		"end":       queryTimestamp(query.EndTime),
	}
	if query.Granularity == "day" {
		parameters["zone"] = cmp.Or(query.TimeZone, "UTC")
	}

	return bucket, parameters, nil
}
