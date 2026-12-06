package clickhouse

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/ClickHouse/clickhouse-go/v2"
	"github.com/ClickHouse/clickhouse-go/v2/lib/driver"

	"github.com/lgc202/ingate/internal/pkg/accesslog"
)

// Reader 使用只读连接查询访问记录与分钟统计。
type Reader struct {
	conn driver.Conn
}

// NewReader 保存由调用方管理的原生 ClickHouse 连接。
func NewReader(conn driver.Conn) *Reader {
	return &Reader{conn: conn}
}

// List 按入口状态和模型属性筛选公网请求。候选查询只读取请求标识和筛选所需的字段。
func (r *Reader) List(ctx context.Context, query accesslog.Query) (records []accesslog.Record, readErr error) {
	scope, match, parameters := listConditions(query)
	const orderBy = " ORDER BY start_time DESC, request_id DESC"
	const limit = " LIMIT {limit:UInt32}"
	page := "SELECT start_time, request_id FROM access_log_events WHERE " + scope + " AND " + match +
		orderBy + " LIMIT 1 BY start_time, request_id" + limit
	if model := modelConditions(query, parameters); model != "" {
		// 用排序键前缀归并两种事件。匹配成功的请求才进入页内详情查询。
		page = "SELECT start_time, request_id FROM access_log_events WHERE " + scope +
			" AND ((" + match + ") OR (" + model + ")) GROUP BY namespace, start_time, request_id" +
			" HAVING min(event_type) != max(event_type)" + orderBy + limit
	}

	statement := `WITH page AS (` + page + `)
	SELECT toString(request_id), start_time,
			anyIf(method, event_type = 'access_log') AS http_method,
			anyIf(path, event_type = 'access_log') AS http_path,
			anyIf(status_code, event_type = 'access_log') AS http_status,
			anyIf(duration_ms, event_type = 'access_log') AS http_duration,
			anyIf(route_name, event_type = 'access_log') AS http_route,
			anyIf(upstream_cluster, event_type = 'access_log') AS http_cluster,
			anyIf(response_detail, event_type = 'access_log') AS http_detail,
			countIf(event_type = 'model_log') AS model_count,
			anyIf(route_name, event_type = 'model_log') AS model_route,
			anyIf(consumer_name, event_type = 'model_log') AS caller,
			anyIf(backend_name, event_type = 'model_log') AS backend,
			anyIf(requested_model, event_type = 'model_log') AS requested,
			anyIf(upstream_model, event_type = 'model_log') AS upstream,
			anyIf(input_tokens, event_type = 'model_log') AS used_input,
			anyIf(output_tokens, event_type = 'model_log') AS used_output,
			anyIf(interrupted, event_type = 'model_log') AS stream_interrupted,
			anyIf(reason, event_type = 'model_log') AS model_reason
	FROM access_log_events
	WHERE ` + scope + ` AND (start_time, request_id) IN page
	GROUP BY namespace, start_time, request_id
	ORDER BY start_time DESC, request_id DESC
	SETTINGS optimize_aggregation_in_order = 1`
	ctx = clickhouse.Context(ctx, clickhouse.WithParameters(parameters))
	rows, err := r.conn.Query(ctx, statement)
	if err != nil {
		return nil, fmt.Errorf("query access logs: %w", err)
	}

	defer func() {
		if err := rows.Close(); err != nil {
			readErr = errors.Join(readErr, fmt.Errorf("close access log results: %w", err))
		}
	}()

	for rows.Next() {
		record, err := scanRecord(rows)
		if err != nil {
			return nil, err
		}

		records = append(records, record)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read access logs: %w", err)
	}

	return records, nil
}

func listConditions(query accesslog.Query) (string, string, clickhouse.Parameters) {
	parameters := clickhouse.Parameters{
		"namespace":   query.Namespace,
		"limit":       strconv.Itoa(query.Limit),
		"detail_days": strconv.Itoa(accesslog.DetailRetentionDays - 1),
	}
	where := []string{
		"namespace = {namespace:String}",
		"start_time >= subtractDays(toStartOfDay(now('UTC')), {detail_days:UInt8})",
	}
	if !query.StartTime.IsZero() {
		where = append(where, "start_time >= {start:DateTime64(3, 'UTC')}")
		parameters["start"] = queryTimestamp(ceilMillisecond(query.StartTime))
	}

	if !query.EndTime.IsZero() {
		where = append(where, "start_time < {end:DateTime64(3, 'UTC')}")
		parameters["end"] = queryTimestamp(ceilMillisecond(query.EndTime))
	}

	if query.RequestID != "" {
		where = append(where, "request_id = {request_id:UUID}")
		parameters["request_id"] = query.RequestID
	}

	if !query.BeforeTime.IsZero() {
		where = append(where, "(start_time, request_id) < ({before:DateTime64(3, 'UTC')}, {before_id:UUID})")
		parameters["before"] = queryTimestamp(query.BeforeTime)
		parameters["before_id"] = query.BeforeRequestID
	}

	match := "event_type = 'access_log'"
	if query.StatusCode != 0 {
		match += " AND status_code = {status:UInt16}"
		parameters["status"] = strconv.FormatInt(int64(query.StatusCode), 10)
	}

	return strings.Join(where, " AND "), match, parameters
}

func modelConditions(query accesslog.Query, parameters clickhouse.Parameters) string {
	if !query.ModelOnly && query.ConsumerName == "" && query.RequestedModel == "" && query.UpstreamModel == "" {
		return ""
	}

	where := []string{"event_type = 'model_log'"}
	if query.ConsumerName != "" {
		where = append(where, "consumer_name = {caller:String}")
		parameters["caller"] = query.ConsumerName
	}

	if query.RequestedModel != "" {
		where = append(where, "requested_model = {requested_model:String}")
		parameters["requested_model"] = accesslog.Truncate(query.RequestedModel, accesslog.MaxModelNameRunes)
	}

	if query.UpstreamModel != "" {
		where = append(where, "upstream_model = {upstream_model:String}")
		parameters["upstream_model"] = accesslog.Truncate(query.UpstreamModel, accesslog.MaxModelNameRunes)
	}

	return strings.Join(where, " AND ")
}

func scanRecord(rows driver.Rows) (accesslog.Record, error) {
	var record accesslog.Record
	var model accesslog.Model
	var status uint16
	var modelCount uint64
	entry := &record.Entry
	err := rows.Scan(
		&entry.RequestID, &entry.StartTime, &entry.Method, &entry.Path, &status, &entry.DurationMS,
		&entry.RouteName, &entry.UpstreamCluster, &entry.ResponseDetail, &modelCount,
		&model.RouteName, &model.ConsumerName, &model.BackendName, &model.RequestedModel, &model.UpstreamModel,
		&model.InputTokens, &model.OutputTokens, &model.Interrupted, &model.Reason,
	)
	if err != nil {
		return accesslog.Record{}, fmt.Errorf("scan access log: %w", err)
	}

	entry.StatusCode = uint32(status)
	if modelCount > 0 {
		record.Model = &model
	}

	return record, nil
}

func queryTimestamp(t time.Time) string {
	return t.UTC().Format("2006-01-02 15:04:05.000")
}

// ceilMillisecond 保持两侧半开区间语义，因为库中的开始时间只到毫秒。
func ceilMillisecond(t time.Time) time.Time {
	return t.Add(time.Millisecond - time.Nanosecond).Truncate(time.Millisecond)
}
