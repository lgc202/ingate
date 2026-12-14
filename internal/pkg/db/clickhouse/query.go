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

// List 按入口状态、模型和 MCP 属性筛选公网请求。候选查询只读取请求标识和筛选所需的字段。
func (r *Reader) List(ctx context.Context, query accesslog.Query) (records []accesslog.Record, readErr error) {
	hasModel := hasModelFilter(query)
	hasMCP := hasMCPFilter(query)
	if hasModel && hasMCP {
		return nil, errors.New("model and MCP filters are mutually exclusive")
	}

	if !query.BeforeTime.IsZero() && !accesslog.ValidRequestID(query.BeforeRequestID) {
		return nil, errors.New("before_time requires a valid before_request_id")
	}

	if query.BeforeTime.IsZero() && query.BeforeRequestID != "" {
		return nil, errors.New("before_request_id requires before_time")
	}

	scope, match, parameters := listConditions(query)
	const orderBy = " ORDER BY start_time DESC, request_id DESC"
	const limit = " LIMIT {limit:UInt32}"
	page := "SELECT start_time, request_id FROM access_log_events WHERE " + scope + " AND " + match +
		orderBy + " LIMIT 1 BY start_time, request_id" + limit
	if detail := detailConditions(query, parameters); detail != "" {
		// 用排序键前缀归并入口与详情事件。入口与对应详情均匹配的请求才进入页内查询。
		page = "SELECT start_time, request_id FROM access_log_events WHERE " + scope +
			" AND ((" + match + ") OR (" + detail + ")) GROUP BY namespace, start_time, request_id" +
			" HAVING min(event_type) = 'access_log' AND max(event_type) != 'access_log'" + orderBy + limit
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
			anyIf(rate_limit_rule, event_type = 'access_log') AS http_rate_limit_rule,
			countIf(event_type = 'model_log') AS model_count,
			anyIf(route_name, event_type = 'model_log') AS model_route,
			anyIf(consumer_name, event_type = 'model_log') AS caller,
			anyIf(backend_name, event_type = 'model_log') AS backend,
			anyIf(requested_model, event_type = 'model_log') AS requested,
			anyIf(upstream_model, event_type = 'model_log') AS upstream,
			anyIf(input_tokens, event_type = 'model_log') AS used_input,
			anyIf(output_tokens, event_type = 'model_log') AS used_output,
			anyIf(interrupted, event_type = 'model_log') AS stream_interrupted,
			anyIf(reason, event_type = 'model_log') AS model_reason,
			anyIf(fallback, event_type = 'model_log') AS model_fallback,
			anyIf(attempt_count, event_type = 'model_log') AS model_attempt_count,
			countIf(event_type = 'mcp_log') AS mcp_count,
			anyIf(route_name, event_type = 'mcp_log') AS mcp_route,
			anyIf(consumer_name, event_type = 'mcp_log') AS mcp_caller,
			anyIf(backend_name, event_type = 'mcp_log') AS mcp_backend,
			anyIf(mcp_method, event_type = 'mcp_log') AS mcp_method_name,
			anyIf(mcp_name, event_type = 'mcp_log') AS mcp_target_name,
			anyIf(interrupted, event_type = 'mcp_log') AS mcp_interrupted,
			anyIf(reason, event_type = 'mcp_log') AS mcp_reason
	FROM access_log_events
	WHERE ` + scope + ` AND (start_time, request_id) IN page
	GROUP BY namespace, start_time, request_id
	ORDER BY start_time DESC, request_id DESC
	SETTINGS optimize_aggregation_in_order = 1`

	return queryRows(ctx, r.conn, parameters, statement, "access logs", scanRecord)
}

func queryRows[T any](
	ctx context.Context,
	conn driver.Conn,
	parameters clickhouse.Parameters,
	statement string,
	label string,
	scan func(driver.Rows) (T, error),
) (items []T, readErr error) {
	ctx = clickhouse.Context(ctx, clickhouse.WithParameters(parameters))
	rows, err := conn.Query(ctx, statement)
	if err != nil {
		return nil, fmt.Errorf("query %s: %w", label, err)
	}

	defer func() {
		if err := rows.Close(); err != nil {
			readErr = errors.Join(readErr, fmt.Errorf("close %s results: %w", label, err))
		}
	}()

	for rows.Next() {
		item, err := scan(rows)
		if err != nil {
			return nil, fmt.Errorf("scan %s: %w", label, err)
		}

		items = append(items, item)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read %s: %w", label, err)
	}

	return items, nil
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

func hasModelFilter(query accesslog.Query) bool {
	return query.ModelOnly || query.RequestedModel != "" || query.UpstreamModel != ""
}

func hasMCPFilter(query accesslog.Query) bool {
	return query.MCPOnly || query.MCPMethod != "" || query.MCPName != ""
}

func detailConditions(query accesslog.Query, parameters clickhouse.Parameters) string {
	hasModel := hasModelFilter(query)
	hasMCP := hasMCPFilter(query)
	if !hasModel && !hasMCP && query.ConsumerName == "" {
		return ""
	}

	var where []string
	switch {
	case hasModel:
		where = append(where, "event_type = 'model_log'")
	case hasMCP:
		where = append(where, "event_type = 'mcp_log'")
	default:
		where = append(where, "event_type IN ('model_log', 'mcp_log')")
	}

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

	if query.MCPMethod != "" {
		where = append(where, "mcp_method = {mcp_method:String}")
		parameters["mcp_method"] = accesslog.Truncate(query.MCPMethod, accesslog.MaxMCPMethodRunes)
	}

	if query.MCPName != "" {
		where = append(where, "mcp_name = {mcp_name:String}")
		parameters["mcp_name"] = accesslog.Truncate(query.MCPName, accesslog.MaxMCPNameRunes)
	}

	return strings.Join(where, " AND ")
}

func scanRecord(rows driver.Rows) (accesslog.Record, error) {
	var record accesslog.Record
	var model accesslog.Model
	var mcp accesslog.MCP
	var status, attemptCount uint16
	var modelCount, mcpCount uint64
	entry := &record.Entry
	err := rows.Scan(
		&entry.RequestID, &entry.StartTime, &entry.Method, &entry.Path, &status, &entry.DurationMS,
		&entry.RouteName, &entry.UpstreamCluster, &entry.ResponseDetail, &entry.RateLimitRule,
		&modelCount,
		&model.RouteName, &model.ConsumerName, &model.BackendName, &model.RequestedModel, &model.UpstreamModel,
		&model.InputTokens, &model.OutputTokens, &model.Interrupted, &model.Reason,
		&model.Fallback, &attemptCount,
		&mcpCount, &mcp.RouteName, &mcp.ConsumerName, &mcp.BackendName, &mcp.MCPMethod, &mcp.MCPName,
		&mcp.Interrupted, &mcp.Reason,
	)
	if err != nil {
		return accesslog.Record{}, err
	}

	entry.StatusCode = uint32(status)
	model.AttemptCount = uint32(attemptCount)
	if modelCount > 0 {
		record.Model = &model
	}

	if mcpCount > 0 {
		record.MCP = &mcp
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
