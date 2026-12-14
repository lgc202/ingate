// Package store 管理访问日志在 ClickHouse 中的写入和只读查询。
package store

import (
	"context"
	"fmt"

	"github.com/ClickHouse/clickhouse-go/v2"
	"github.com/ClickHouse/clickhouse-go/v2/lib/driver"

	alsv1 "github.com/lgc202/ingate/api/als/v1"
	"github.com/lgc202/ingate/internal/pkg/accesslog"
)

// WriteEvents 同步写入已校验的事件。物化视图失败时保留原始错误。
func WriteEvents(ctx context.Context, conn driver.Conn, events []*alsv1.AccessEvent) (writeErr error) {
	if len(events) == 0 {
		return nil
	}

	ctx = clickhouse.Context(ctx, clickhouse.WithSettings(clickhouse.Settings{
		"async_insert":                     0,
		"materialized_views_ignore_errors": 0,
	}))
	batch, err := conn.PrepareBatch(ctx, `INSERT INTO access_log_events
		(namespace, request_id, start_time, event_type, method, path, status_code, duration_ms,
		 route_name, upstream_cluster, response_detail, rate_limit_rule, consumer_name, backend_name,
		 requested_model, upstream_model, input_tokens, output_tokens, interrupted, reason,
		 fallback, attempt_count, mcp_method, mcp_name)`)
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
		access, model, mcp := event.GetAccessLog(), event.GetModelLog(), event.GetMcpLog()
		route := access.GetRouteName()
		statusCode := uint16(access.GetStatusCode())
		consumer, backend, interrupted, reason := "", "", false, ""
		var inputTokens, outputTokens *uint64
		switch {
		case model != nil:
			route = model.GetRouteName()
			consumer = model.GetConsumerName()
			backend = model.GetBackendName()
			inputTokens, outputTokens = model.InputTokens, model.OutputTokens
			interrupted = model.GetInterrupted()
			reason = model.GetReason()
		case mcp != nil:
			route = mcp.GetRouteName()
			statusCode = uint16(mcp.GetStatusCode())
			consumer = mcp.GetConsumerName()
			backend = mcp.GetBackendName()
			interrupted = mcp.GetInterrupted()
			reason = mcp.GetReason()
		}

		err := batch.Append(
			event.GetNamespace(), event.GetRequestId(), event.GetStartTime().AsTime(), accesslog.EventType(event),
			access.GetMethod(), access.GetPath(), statusCode, access.GetDurationMs(),
			route, access.GetUpstreamCluster(), access.GetResponseDetail(),
			access.GetRateLimitRule(),
			consumer, backend, model.GetRequestedModel(), model.GetUpstreamModel(),
			inputTokens, outputTokens, interrupted, reason,
			model.GetFallback(), uint16(model.GetAttemptCount()),
			mcp.GetMcpMethod(), mcp.GetMcpName(),
		)
		if err != nil {
			return fmt.Errorf("append access log event: %w", err)
		}
	}

	if err := batch.Send(); err != nil {
		return fmt.Errorf("insert access log events: %w", err)
	}

	return nil
}
