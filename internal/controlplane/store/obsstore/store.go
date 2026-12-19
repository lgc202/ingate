// Package obsstore 封装控制面对 ClickHouse 可观测明细与用量统计的只读查询。
package obsstore

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/ClickHouse/clickhouse-go/v2/lib/driver"
	"github.com/huandu/go-sqlbuilder"

	"github.com/lgc202/ingate/internal/pkg/accesslog"
)

// Store 使用只读连接查询访问记录与分钟统计。
type Store struct {
	conn driver.Conn
}

type recordRow struct {
	RequestID         string    `ch:"request_id"`
	StartTime         time.Time `ch:"start_time"`
	Method            string    `ch:"http_method"`
	Path              string    `ch:"http_path"`
	StatusCode        uint16    `ch:"http_status"`
	DurationMS        uint64    `ch:"http_duration"`
	RouteName         string    `ch:"http_route"`
	UpstreamCluster   string    `ch:"http_cluster"`
	ResponseDetail    string    `ch:"http_detail"`
	RateLimitRule     string    `ch:"http_rate_limit_rule"`
	ModelCount        uint64    `ch:"model_count"`
	ModelRoute        string    `ch:"model_route"`
	ModelConsumer     string    `ch:"caller"`
	ModelBackend      string    `ch:"backend"`
	RequestedModel    string    `ch:"requested"`
	UpstreamModel     string    `ch:"upstream"`
	InputTokens       *uint64   `ch:"used_input"`
	OutputTokens      *uint64   `ch:"used_output"`
	ModelInterrupted  bool      `ch:"stream_interrupted"`
	ModelReason       string    `ch:"model_reason"`
	ModelFallback     bool      `ch:"model_fallback"`
	ModelAttemptCount uint16    `ch:"model_attempt_count"`
	MCPCount          uint64    `ch:"mcp_count"`
	MCPRoute          string    `ch:"mcp_route"`
	MCPConsumer       string    `ch:"mcp_caller"`
	MCPBackend        string    `ch:"mcp_backend"`
	MCPMethod         string    `ch:"mcp_method_name"`
	MCPName           string    `ch:"mcp_target_name"`
	MCPInterrupted    bool      `ch:"mcp_interrupted"`
	MCPReason         string    `ch:"mcp_reason"`
}

// New 构造基于原生 ClickHouse 连接的只读观测查询 Store。
func New(conn driver.Conn) *Store {
	return &Store{conn: conn}
}

// List 按入口状态、模型和 MCP 属性筛选公网请求。候选查询只读取请求标识和筛选所需的字段。
func (s *Store) List(ctx context.Context, query accesslog.Query) ([]accesslog.Record, error) {
	if hasModelFilter(query) && hasMCPFilter(query) {
		return nil, errors.New("model and MCP filters are mutually exclusive")
	}

	if !query.BeforeTime.IsZero() && !accesslog.ValidRequestID(query.BeforeRequestID) {
		return nil, errors.New("before_time requires a valid before_request_id")
	}

	if query.BeforeTime.IsZero() && query.BeforeRequestID != "" {
		return nil, errors.New("before_request_id requires before_time")
	}

	statement, args := buildListQuery(query)
	rows, err := selectRows[recordRow](ctx, s.conn, statement, args, "access logs")
	if err != nil {
		return nil, err
	}

	records := make([]accesslog.Record, len(rows))
	for i, row := range rows {
		records[i] = row.toRecord()
	}

	return records, nil
}

func (r recordRow) toRecord() accesslog.Record {
	record := accesslog.Record{
		Entry: accesslog.Entry{
			RequestID:       r.RequestID,
			StartTime:       r.StartTime,
			DurationMS:      r.DurationMS,
			Method:          r.Method,
			Path:            r.Path,
			RouteName:       r.RouteName,
			UpstreamCluster: r.UpstreamCluster,
			StatusCode:      uint32(r.StatusCode),
			ResponseDetail:  r.ResponseDetail,
			RateLimitRule:   r.RateLimitRule,
		},
	}

	if r.ModelCount > 0 {
		record.Model = &accesslog.Model{
			RouteName:      r.ModelRoute,
			ConsumerName:   r.ModelConsumer,
			BackendName:    r.ModelBackend,
			RequestedModel: r.RequestedModel,
			UpstreamModel:  r.UpstreamModel,
			InputTokens:    r.InputTokens,
			OutputTokens:   r.OutputTokens,
			Interrupted:    r.ModelInterrupted,
			Reason:         r.ModelReason,
			Fallback:       r.ModelFallback,
			AttemptCount:   uint32(r.ModelAttemptCount),
		}
	}

	if r.MCPCount > 0 {
		record.MCP = &accesslog.MCP{
			RouteName:    r.MCPRoute,
			ConsumerName: r.MCPConsumer,
			BackendName:  r.MCPBackend,
			MCPMethod:    r.MCPMethod,
			MCPName:      r.MCPName,
			Interrupted:  r.MCPInterrupted,
			Reason:       r.MCPReason,
		}
	}

	return record
}

func selectRows[T any](
	ctx context.Context,
	conn driver.Conn,
	statement string,
	args []any,
	label string,
) ([]T, error) {
	var rows []T
	if err := conn.Select(ctx, &rows, statement, args...); err != nil {
		return nil, fmt.Errorf("query %s: %w", label, err)
	}

	return rows, nil
}

func buildListQuery(query accesslog.Query) (string, []any) {
	page := buildListPageQuery(query)
	cte := sqlbuilder.ClickHouse.NewCTEBuilder().With(
		sqlbuilder.ClickHouse.NewCTEQueryBuilder().Table("page").As(page),
	)

	sb := cte.Select(
		"toString(request_id) AS request_id",
		"start_time",
		"anyIf(method, event_type = 'access_log') AS http_method",
		"anyIf(path, event_type = 'access_log') AS http_path",
		"anyIf(status_code, event_type = 'access_log') AS http_status",
		"anyIf(duration_ms, event_type = 'access_log') AS http_duration",
		"anyIf(route_name, event_type = 'access_log') AS http_route",
		"anyIf(upstream_cluster, event_type = 'access_log') AS http_cluster",
		"anyIf(response_detail, event_type = 'access_log') AS http_detail",
		"anyIf(rate_limit_rule, event_type = 'access_log') AS http_rate_limit_rule",
		"countIf(event_type = 'model_log') AS model_count",
		"anyIf(route_name, event_type = 'model_log') AS model_route",
		"anyIf(consumer_name, event_type = 'model_log') AS caller",
		"anyIf(backend_name, event_type = 'model_log') AS backend",
		"anyIf(requested_model, event_type = 'model_log') AS requested",
		"anyIf(upstream_model, event_type = 'model_log') AS upstream",
		"anyIf(input_tokens, event_type = 'model_log') AS used_input",
		"anyIf(output_tokens, event_type = 'model_log') AS used_output",
		"anyIf(interrupted, event_type = 'model_log') AS stream_interrupted",
		"anyIf(reason, event_type = 'model_log') AS model_reason",
		"anyIf(fallback, event_type = 'model_log') AS model_fallback",
		"anyIf(attempt_count, event_type = 'model_log') AS model_attempt_count",
		"countIf(event_type = 'mcp_log') AS mcp_count",
		"anyIf(route_name, event_type = 'mcp_log') AS mcp_route",
		"anyIf(consumer_name, event_type = 'mcp_log') AS mcp_caller",
		"anyIf(backend_name, event_type = 'mcp_log') AS mcp_backend",
		"anyIf(mcp_method, event_type = 'mcp_log') AS mcp_method_name",
		"anyIf(mcp_name, event_type = 'mcp_log') AS mcp_target_name",
		"anyIf(interrupted, event_type = 'mcp_log') AS mcp_interrupted",
		"anyIf(reason, event_type = 'mcp_log') AS mcp_reason",
	).From("access_log_events")

	applyScopeFilters(sb, query)
	sb.Where("(start_time, request_id) IN page")
	sb.GroupBy("namespace", "start_time", "request_id")
	sb.OrderBy("start_time DESC", "request_id DESC")
	sb.SQL("SETTINGS optimize_aggregation_in_order = 1")

	return sb.Build()
}

func buildListPageQuery(query accesslog.Query) *sqlbuilder.SelectBuilder {
	page := sqlbuilder.ClickHouse.NewSelectBuilder()
	page.Select("start_time", "request_id").From("access_log_events")
	applyScopeFilters(page, query)

	entryMatch := entryMatchCondition(page, query)
	if detailMatch := detailMatchCondition(page, query); detailMatch != "" {
		// 用排序键前缀归并入口与详情事件。入口与对应详情均匹配的请求才进入页内查询。
		page.Where(page.Or(entryMatch, detailMatch))
		page.GroupBy("namespace", "start_time", "request_id")
		page.Having("min(event_type) = 'access_log'", "max(event_type) != 'access_log'")
		page.OrderBy("start_time DESC", "request_id DESC")
		page.Limit(query.Limit)

		return page
	}

	page.Where(entryMatch)
	page.OrderBy("start_time DESC", "request_id DESC")
	page.SQL("LIMIT 1 BY start_time, request_id LIMIT " + page.Var(uint32(query.Limit)))

	return page
}

func applyScopeFilters(sb *sqlbuilder.SelectBuilder, query accesslog.Query) {
	sb.Where(
		sb.Equal("namespace", query.Namespace),
		"start_time >= subtractDays(toStartOfDay(now('UTC')), "+sb.Var(uint8(accesslog.DetailRetentionDays-1))+")",
	)
	if !query.StartTime.IsZero() {
		sb.Where("start_time >= " + utcMillisExpr(sb, ceilMillisecond(query.StartTime)))
	}

	if !query.EndTime.IsZero() {
		sb.Where("start_time < " + utcMillisExpr(sb, ceilMillisecond(query.EndTime)))
	}

	if query.RequestID != "" {
		sb.Where(sb.Equal("request_id", query.RequestID))
	}

	if !query.BeforeTime.IsZero() {
		sb.Where("(start_time, request_id) < (" + utcMillisExpr(sb, query.BeforeTime) + ", " + sb.Var(query.BeforeRequestID) + ")")
	}
}

func entryMatchCondition(sb *sqlbuilder.SelectBuilder, query accesslog.Query) string {
	exprs := []string{sb.Equal("event_type", "access_log")}
	if query.StatusCode != 0 {
		exprs = append(exprs, sb.Equal("status_code", uint16(query.StatusCode)))
	}

	return sb.And(exprs...)
}

func detailMatchCondition(sb *sqlbuilder.SelectBuilder, query accesslog.Query) string {
	hasModel := hasModelFilter(query)
	hasMCP := hasMCPFilter(query)
	if !hasModel && !hasMCP && query.ConsumerName == "" {
		return ""
	}

	var exprs []string
	switch {
	case hasModel:
		exprs = append(exprs, sb.Equal("event_type", "model_log"))
	case hasMCP:
		exprs = append(exprs, sb.Equal("event_type", "mcp_log"))
	default:
		exprs = append(exprs, sb.In("event_type", "model_log", "mcp_log"))
	}

	if query.ConsumerName != "" {
		exprs = append(exprs, sb.Equal("consumer_name", query.ConsumerName))
	}

	if query.RequestedModel != "" {
		exprs = append(exprs, sb.Equal("requested_model", accesslog.Truncate(query.RequestedModel, accesslog.MaxModelNameRunes)))
	}

	if query.UpstreamModel != "" {
		exprs = append(exprs, sb.Equal("upstream_model", accesslog.Truncate(query.UpstreamModel, accesslog.MaxModelNameRunes)))
	}

	if query.MCPMethod != "" {
		exprs = append(exprs, sb.Equal("mcp_method", accesslog.Truncate(query.MCPMethod, accesslog.MaxMCPMethodRunes)))
	}

	if query.MCPName != "" {
		exprs = append(exprs, sb.Equal("mcp_name", accesslog.Truncate(query.MCPName, accesslog.MaxMCPNameRunes)))
	}

	return sb.And(exprs...)
}

func hasModelFilter(query accesslog.Query) bool {
	return query.ModelOnly || query.RequestedModel != "" || query.UpstreamModel != ""
}

func hasMCPFilter(query accesslog.Query) bool {
	return query.MCPOnly || query.MCPMethod != "" || query.MCPName != ""
}

// utcMillisExpr 将 Go 时间显式编码为 DateTime64(3, 'UTC')，避免 clickhouse-go 位置参数把 time.Time 截断到秒。
func utcMillisExpr(sb *sqlbuilder.SelectBuilder, t time.Time) string {
	return "fromUnixTimestamp64Milli(" + sb.Var(t.UTC().UnixMilli()) + ", 'UTC')"
}

// ceilMillisecond 保持两侧半开区间语义，因为库中的开始时间只到毫秒。
func ceilMillisecond(t time.Time) time.Time {
	return t.Add(time.Millisecond - time.Nanosecond).Truncate(time.Millisecond)
}
