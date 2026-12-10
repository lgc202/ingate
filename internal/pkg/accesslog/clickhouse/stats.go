package clickhouse

import (
	"context"
	"errors"
	"fmt"

	"github.com/ClickHouse/clickhouse-go/v2"

	"github.com/lgc202/ingate/internal/pkg/accesslog"
)

// Stats 读取预聚合结果，合并尚未后台合并的部分行。
func (r *Reader) Stats(ctx context.Context, query accesslog.StatsQuery) (buckets []accesslog.StatsBucket, readErr error) {
	bucket, parameters, err := statsBucketQuery(query)
	if err != nil {
		return nil, err
	}

	ctx = clickhouse.Context(ctx, clickhouse.WithParameters(parameters))
	rows, err := r.conn.Query(ctx, `SELECT `+bucket+` AS bucket_start,
		sum(request_count), sum(response_4xx_count), sum(response_5xx_count), sum(duration_ms_sum),
		sum(input_tokens_sum), sum(input_tokens_count), sum(output_tokens_sum), sum(output_tokens_count)
		FROM access_log_minute_stats
		WHERE namespace = {namespace:String} AND minute_start >= {start:DateTime64(3, 'UTC')}
			AND minute_start < {end:DateTime64(3, 'UTC')}
		GROUP BY bucket_start ORDER BY bucket_start`)
	if err != nil {
		return nil, fmt.Errorf("query access log stats: %w", err)
	}

	defer func() {
		if err := rows.Close(); err != nil {
			readErr = errors.Join(readErr, fmt.Errorf("close access log stats results: %w", err))
		}
	}()

	for rows.Next() {
		var result accesslog.StatsBucket
		value := &result.Stats
		err := rows.Scan(
			&result.StartTime, &value.Requests, &value.Responses4xx, &value.Responses5xx, &value.DurationMS,
			&value.InputTokens, &value.InputSamples, &value.OutputTokens, &value.OutputSamples,
		)
		if err != nil {
			return nil, fmt.Errorf("scan access log stats: %w", err)
		}

		buckets = append(buckets, result)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read access log stats: %w", err)
	}

	return buckets, nil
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
		parameters["zone"] = query.TimeZone
	}

	return bucket, parameters, nil
}
