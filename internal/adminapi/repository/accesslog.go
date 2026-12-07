package repository

import (
	"context"
	"errors"

	"github.com/lgc202/ingate/internal/pkg/accesslog"
)

// ErrAccessLogUnavailable 表示部署未配置访问日志读取端。
var ErrAccessLogUnavailable = errors.New("access log store is not configured")

// AccessLogStore 是访问日志查询使用的外部存储边界。
type AccessLogStore interface {
	List(context.Context, accesslog.Query) ([]accesslog.Record, error)
	Stats(context.Context, accesslog.StatsQuery) ([]accesslog.StatsBucket, error)
	ModelUsage(context.Context, accesslog.ModelUsageQuery) ([]accesslog.ModelUsageGroup, error)
	MCPUsageStats(context.Context, accesslog.StatsQuery) ([]accesslog.MCPUsageBucket, error)
	MCPUsage(context.Context, accesslog.MCPUsageQuery) ([]accesslog.MCPUsageGroup, error)
}

// AccessLog 为管理端查询提供统一的访问日志存储入口。
type AccessLog struct {
	store AccessLogStore
}

// NewAccessLog 装配只读存储。nil 表示当前部署未启用访问日志查询。
func NewAccessLog(store AccessLogStore) *AccessLog {
	return &AccessLog{store: store}
}

// List 按入口响应、模型和 MCP 属性读取请求明细。
func (r *AccessLog) List(ctx context.Context, query accesslog.Query) ([]accesslog.Record, error) {
	if r.store == nil {
		return nil, ErrAccessLogUnavailable
	}

	return r.store.List(ctx, query)
}

// Stats 读取访问日志的时间桶。
func (r *AccessLog) Stats(ctx context.Context, query accesslog.StatsQuery) ([]accesslog.StatsBucket, error) {
	if r.store == nil {
		return nil, ErrAccessLogUnavailable
	}

	return r.store.Stats(ctx, query)
}

// ModelUsage 读取按指定维度聚合的模型用量。
func (r *AccessLog) ModelUsage(ctx context.Context, query accesslog.ModelUsageQuery) ([]accesslog.ModelUsageGroup, error) {
	if r.store == nil {
		return nil, ErrAccessLogUnavailable
	}

	return r.store.ModelUsage(ctx, query)
}

// MCPUsageStats 读取 MCP 调用统计的时间桶。
func (r *AccessLog) MCPUsageStats(ctx context.Context, query accesslog.StatsQuery) ([]accesslog.MCPUsageBucket, error) {
	if r.store == nil {
		return nil, ErrAccessLogUnavailable
	}

	return r.store.MCPUsageStats(ctx, query)
}

// MCPUsage 读取按指定维度聚合的 MCP 调用分布。
func (r *AccessLog) MCPUsage(ctx context.Context, query accesslog.MCPUsageQuery) ([]accesslog.MCPUsageGroup, error) {
	if r.store == nil {
		return nil, ErrAccessLogUnavailable
	}

	return r.store.MCPUsage(ctx, query)
}
