// Package clickhouse 管理访问日志的 ClickHouse 写入和只读查询。
package clickhouse

import (
	"context"
	"crypto/tls"
	"fmt"
	"time"

	"github.com/ClickHouse/clickhouse-go/v2"
	"github.com/ClickHouse/clickhouse-go/v2/lib/driver"

	alsv1 "github.com/lgc202/ingate/api/als/v1"
	"github.com/lgc202/ingate/internal/pkg/accesslog"
	"github.com/lgc202/ingate/internal/pkg/accesslog/conf"
)

// Open 配置访问日志连接。调用组件负责探测和关闭。
func Open(config *conf.ClickHouse) (driver.Conn, error) {
	options := &clickhouse.Options{
		Addr: config.GetAddresses(),
		Auth: clickhouse.Auth{
			Database: config.GetDatabase(),
			Username: config.GetUsername(),
			Password: config.GetPassword(),
		},
		DialTimeout: 5 * time.Second,
		ReadTimeout: 10 * time.Second,
	}
	if config.GetTls() {
		options.TLS = &tls.Config{MinVersion: tls.VersionTLS12}
	}

	return clickhouse.Open(options)
}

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
		 mcp_method, mcp_name)`)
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
