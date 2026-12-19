package clickhouse

import (
	"context"
	"fmt"
	"time"

	"github.com/ClickHouse/clickhouse-go/v2"
	"github.com/ClickHouse/clickhouse-go/v2/lib/driver"

	"github.com/lgc202/ingate/internal/pkg/accesslog"
	alsv1 "github.com/lgc202/ingate/internal/pkg/rpc/gen/als/v1"
)

type eventRow struct {
	Namespace       string    `ch:"namespace"`
	RequestID       string    `ch:"request_id"`
	StartTime       time.Time `ch:"start_time"`
	EventType       string    `ch:"event_type"`
	Method          string    `ch:"method"`
	Path            string    `ch:"path"`
	StatusCode      uint16    `ch:"status_code"`
	DurationMS      uint64    `ch:"duration_ms"`
	RouteName       string    `ch:"route_name"`
	UpstreamCluster string    `ch:"upstream_cluster"`
	ResponseDetail  string    `ch:"response_detail"`
	RateLimitRule   string    `ch:"rate_limit_rule"`
	ConsumerName    string    `ch:"consumer_name"`
	BackendName     string    `ch:"backend_name"`
	RequestedModel  string    `ch:"requested_model"`
	UpstreamModel   string    `ch:"upstream_model"`
	InputTokens     *uint64   `ch:"input_tokens"`
	OutputTokens    *uint64   `ch:"output_tokens"`
	Interrupted     bool      `ch:"interrupted"`
	Reason          string    `ch:"reason"`
	Fallback        bool      `ch:"fallback"`
	AttemptCount    uint16    `ch:"attempt_count"`
	MCPMethod       string    `ch:"mcp_method"`
	MCPName         string    `ch:"mcp_name"`
}

// WriteEvents 同步写入已校验的事件。物化视图失败时保留原始错误。
func WriteEvents(ctx context.Context, conn driver.Conn, events []*alsv1.AccessEvent) error {
	return WriteEventsWithToken(ctx, conn, "", events)
}

// WriteEventsWithToken 同步写入已校验的事件，并在提供 batchID 时透传 ClickHouse 块级去重令牌。
// 配合单机 non_replicated_deduplication_window 或集群 ReplicatedReplacingMergeTree，在 MV 触发前拦截重放批次。
func WriteEventsWithToken(
	ctx context.Context,
	conn driver.Conn,
	batchID string,
	events []*alsv1.AccessEvent,
) (writeErr error) {
	if len(events) == 0 {
		return nil
	}

	settings := clickhouse.Settings{
		"async_insert":                     0,
		"materialized_views_ignore_errors": 0,
	}
	if batchID != "" {
		settings["insert_deduplication_token"] = batchID
	}

	ctx = clickhouse.Context(ctx, clickhouse.WithSettings(settings))
	batch, err := conn.PrepareBatch(ctx, "INSERT INTO access_log_events")
	if err != nil {
		return fmt.Errorf("prepare access log insert: %w", err)
	}

	defer func() {
		if !batch.IsSent() {
			if err := batch.Abort(); err != nil && writeErr == nil {
				writeErr = fmt.Errorf("abort access log insert: %w", err)
			}
		}
	}()

	for _, event := range events {
		row := eventRowFromProto(event)
		if err := batch.AppendStruct(&row); err != nil {
			return fmt.Errorf("append access log event: %w", err)
		}
	}

	if err := batch.Send(); err != nil {
		return fmt.Errorf("insert access log events: %w", err)
	}

	return nil
}

func eventRowFromProto(event *alsv1.AccessEvent) eventRow {
	row := eventRow{
		Namespace: event.GetNamespace(),
		RequestID: event.GetRequestId(),
		StartTime: event.GetStartTime().AsTime(),
		EventType: accesslog.EventType(event),
	}

	switch {
	case event.GetAccessLog() != nil:
		access := event.GetAccessLog()
		row.Method = access.GetMethod()
		row.Path = access.GetPath()
		row.StatusCode = uint16(access.GetStatusCode())
		row.DurationMS = access.GetDurationMs()
		row.RouteName = access.GetRouteName()
		row.UpstreamCluster = access.GetUpstreamCluster()
		row.ResponseDetail = access.GetResponseDetail()
		row.RateLimitRule = access.GetRateLimitRule()
	case event.GetModelLog() != nil:
		model := event.GetModelLog()
		row.RouteName = model.GetRouteName()
		row.ConsumerName = model.GetConsumerName()
		row.BackendName = model.GetBackendName()
		row.RequestedModel = model.GetRequestedModel()
		row.UpstreamModel = model.GetUpstreamModel()
		row.InputTokens = model.InputTokens
		row.OutputTokens = model.OutputTokens
		row.Interrupted = model.GetInterrupted()
		row.Reason = model.GetReason()
		row.Fallback = model.GetFallback()
		row.AttemptCount = uint16(model.GetAttemptCount())
	case event.GetMcpLog() != nil:
		mcp := event.GetMcpLog()
		row.RouteName = mcp.GetRouteName()
		row.StatusCode = uint16(mcp.GetStatusCode())
		row.ConsumerName = mcp.GetConsumerName()
		row.BackendName = mcp.GetBackendName()
		row.Interrupted = mcp.GetInterrupted()
		row.Reason = mcp.GetReason()
		row.MCPMethod = mcp.GetMcpMethod()
		row.MCPName = mcp.GetMcpName()
	}

	return row
}
