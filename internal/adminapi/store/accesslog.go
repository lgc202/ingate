package store

import (
	"context"

	"github.com/lgc202/ingate/internal/adminapi/errno"
	"github.com/lgc202/ingate/internal/pkg/accesslog"
)

// AccessLogReader 是访问日志查询使用的外部只读存储边界。
type AccessLogReader interface {
	List(context.Context, accesslog.Query) ([]accesslog.Record, error)
	Stats(context.Context, accesslog.StatsQuery) ([]accesslog.StatsBucket, error)
	ModelUsage(context.Context, accesslog.ModelUsageQuery) ([]accesslog.ModelUsageGroup, error)
	MCPUsageStats(context.Context, accesslog.StatsQuery) ([]accesslog.MCPUsageBucket, error)
	MCPUsage(context.Context, accesslog.MCPUsageQuery) ([]accesslog.MCPUsageGroup, error)
}

// AccessLog 为管理端查询提供统一的访问日志存储入口；reader 为 nil 时返回 errno.ErrUnavailable。
type AccessLog struct {
	reader AccessLogReader
}

// NewAccessLogs 装配只读访问日志存储。nil 表示当前部署未启用访问日志查询。
func NewAccessLogs(reader AccessLogReader) *AccessLog {
	return &AccessLog{reader: reader}
}

// List 按入口响应、模型和 MCP 属性读取请求明细。
func (a *AccessLog) List(ctx context.Context, query accesslog.Query) ([]accesslog.Record, error) {
	if a.reader == nil {
		return nil, errno.ErrUnavailable
	}

	return a.reader.List(ctx, query)
}

// Stats 读取访问日志的时间桶。
func (a *AccessLog) Stats(ctx context.Context, query accesslog.StatsQuery) ([]accesslog.StatsBucket, error) {
	if a.reader == nil {
		return nil, errno.ErrUnavailable
	}

	return a.reader.Stats(ctx, query)
}

// ModelUsage 读取按指定维度聚合的模型用量。
func (a *AccessLog) ModelUsage(ctx context.Context, query accesslog.ModelUsageQuery) ([]accesslog.ModelUsageGroup, error) {
	if a.reader == nil {
		return nil, errno.ErrUnavailable
	}

	return a.reader.ModelUsage(ctx, query)
}

// MCPUsageStats 读取 MCP 调用统计的时间桶。
func (a *AccessLog) MCPUsageStats(ctx context.Context, query accesslog.StatsQuery) ([]accesslog.MCPUsageBucket, error) {
	if a.reader == nil {
		return nil, errno.ErrUnavailable
	}

	return a.reader.MCPUsageStats(ctx, query)
}

// MCPUsage 读取按指定维度聚合的 MCP 调用分布。
func (a *AccessLog) MCPUsage(ctx context.Context, query accesslog.MCPUsageQuery) ([]accesslog.MCPUsageGroup, error) {
	if a.reader == nil {
		return nil, errno.ErrUnavailable
	}

	return a.reader.MCPUsage(ctx, query)
}
