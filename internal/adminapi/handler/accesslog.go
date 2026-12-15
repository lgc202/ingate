package handler

import (
	"context"

	"github.com/gin-gonic/gin"

	"github.com/lgc202/ingate/internal/adminapi/api"
	"github.com/lgc202/ingate/internal/adminapi/service"
	"github.com/lgc202/ingate/internal/pkg/accesslog"
	"github.com/lgc202/ingate/internal/pkg/ginx/core"
)

// AccessLogHandler 处理访问日志明细、统计趋势与模型/MCP 用量分组查询。
type AccessLogHandler struct {
	svc *service.AccessLog
}

// NewAccessLog 创建访问日志与用量查询处理器。
func NewAccessLog(svc *service.AccessLog) *AccessLogHandler {
	return &AccessLogHandler{svc: svc}
}

// RegisterRoutes 注册访问日志与用量查询路由。
func (h *AccessLogHandler) RegisterRoutes(rg *gin.RouterGroup) {
	rg.GET("/access-logs", h.List)
	rg.GET("/access-log-stats", h.Stats)
	rg.GET("/model-usage", h.ModelUsage)
	rg.GET("/mcp-usage-stats", h.MCPUsageStats)
	rg.GET("/mcp-usage", h.MCPUsage)
}

// List 按时间范围与筛选条件游标分页列出访问日志。
func (h *AccessLogHandler) List(c *gin.Context) {
	core.HandleQueryRequest(c, h.list)
}

// Stats 查询访问日志总量与时间桶趋势。
func (h *AccessLogHandler) Stats(c *gin.Context) {
	core.HandleQueryRequest(c, h.stats)
}

// ModelUsage 按模型、调用方或后端维度聚合模型 Token 用量。
func (h *AccessLogHandler) ModelUsage(c *gin.Context) {
	core.HandleQueryRequest(c, h.modelUsage)
}

// MCPUsageStats 查询 MCP 调用总量与时间桶趋势。
func (h *AccessLogHandler) MCPUsageStats(c *gin.Context) {
	core.HandleQueryRequest(c, h.mcpUsageStats)
}

// MCPUsage 按工具、调用方或后端维度聚合 MCP 调用统计。
func (h *AccessLogHandler) MCPUsage(c *gin.Context) {
	core.HandleQueryRequest(c, h.mcpUsage)
}

func (h *AccessLogHandler) list(ctx context.Context, req *api.ListAccessLogsRequest) (*api.ListAccessLogsResponse, error) {
	records, next, err := h.svc.List(ctx, accesslog.Query{
		Namespace:      service.NamespaceFromContext(ctx),
		StartTime:      req.StartTime.UTC(),
		EndTime:        req.EndTime.UTC(),
		RequestID:      req.RequestID,
		ConsumerName:   req.ConsumerName,
		StatusCode:     req.StatusCode,
		RequestedModel: req.RequestedModel,
		UpstreamModel:  req.UpstreamModel,
		ModelOnly:      req.ModelOnly,
		MCPOnly:        req.MCPOnly,
		MCPMethod:      req.MCPMethod,
		MCPName:        req.MCPName,
		Limit:          int(req.PageSize),
	}, req.PageToken)
	if err != nil {
		return nil, err
	}

	items := make([]api.AccessLog, len(records))
	for i, record := range records {
		items[i] = toAccessLog(record)
	}

	return &api.ListAccessLogsResponse{
		AccessLogs:    items,
		NextPageToken: next,
	}, nil
}

func (h *AccessLogHandler) stats(ctx context.Context, req *api.AccessLogStatsRequest) (*api.AccessLogStatsResponse, error) {
	buckets, totals, err := h.svc.Stats(ctx, accesslog.StatsQuery{
		Namespace:   service.NamespaceFromContext(ctx),
		StartTime:   req.StartTime.UTC(),
		EndTime:     req.EndTime.UTC(),
		Granularity: req.Granularity,
		TimeZone:    req.TimeZone,
	})
	if err != nil {
		return nil, err
	}

	items := make([]api.AccessLogStatsBucket, len(buckets))
	for i, bucket := range buckets {
		items[i] = api.AccessLogStatsBucket{
			StartTime: timePtr(bucket.StartTime),
			Stats:     toAccessLogStats(bucket.Stats),
		}
	}

	return &api.AccessLogStatsResponse{
		Totals:  toAccessLogStats(totals),
		Buckets: items,
	}, nil
}

func (h *AccessLogHandler) modelUsage(ctx context.Context, req *api.ModelUsageRequest) (*api.ModelUsageResponse, error) {
	groups, err := h.svc.ModelUsage(ctx, accesslog.ModelUsageQuery{
		Namespace: service.NamespaceFromContext(ctx),
		StartTime: req.StartTime.UTC(),
		EndTime:   req.EndTime.UTC(),
		GroupBy:   req.GroupBy,
	})
	if err != nil {
		return nil, err
	}

	items := make([]api.ModelUsageGroup, len(groups))
	for i, group := range groups {
		items[i] = api.ModelUsageGroup{
			Key:          group.Key,
			InputTokens:  group.InputTokens,
			OutputTokens: group.OutputTokens,
		}
	}

	return &api.ModelUsageResponse{Groups: items}, nil
}

func (h *AccessLogHandler) mcpUsageStats(ctx context.Context, req *api.MCPUsageStatsRequest) (*api.MCPUsageStatsResponse, error) {
	buckets, totals, err := h.svc.MCPUsageStats(ctx, accesslog.StatsQuery{
		Namespace:   service.NamespaceFromContext(ctx),
		StartTime:   req.StartTime.UTC(),
		EndTime:     req.EndTime.UTC(),
		Granularity: req.Granularity,
		TimeZone:    req.TimeZone,
	})
	if err != nil {
		return nil, err
	}

	items := make([]api.MCPUsageStatsBucket, len(buckets))
	for i, bucket := range buckets {
		items[i] = api.MCPUsageStatsBucket{
			StartTime: timePtr(bucket.StartTime),
			Stats:     toMCPUsageStats(bucket.Stats),
		}
	}

	return &api.MCPUsageStatsResponse{
		Totals:  toMCPUsageStats(totals),
		Buckets: items,
	}, nil
}

func (h *AccessLogHandler) mcpUsage(ctx context.Context, req *api.MCPUsageRequest) (*api.MCPUsageResponse, error) {
	groups, err := h.svc.MCPUsage(ctx, accesslog.MCPUsageQuery{
		Namespace: service.NamespaceFromContext(ctx),
		StartTime: req.StartTime.UTC(),
		EndTime:   req.EndTime.UTC(),
		GroupBy:   req.GroupBy,
	})
	if err != nil {
		return nil, err
	}

	items := make([]api.MCPUsageGroup, len(groups))
	for i, group := range groups {
		items[i] = api.MCPUsageGroup{
			Key:              group.Key,
			RequestCount:     group.Requests,
			ErrorCount:       group.Errors,
			InterruptedCount: group.Interrupted,
		}
	}

	return &api.MCPUsageResponse{Groups: items}, nil
}

func toAccessLog(record accesslog.Record) api.AccessLog {
	entry := record.Entry
	out := api.AccessLog{
		RequestID:       entry.RequestID,
		StartTime:       timePtr(entry.StartTime),
		DurationMs:      entry.DurationMS,
		Method:          entry.Method,
		Path:            entry.Path,
		RouteName:       entry.RouteName,
		UpstreamCluster: entry.UpstreamCluster,
		StatusCode:      entry.StatusCode,
		ResponseDetail:  entry.ResponseDetail,
		RateLimitRule:   entry.RateLimitRule,
	}
	if modelDetail := record.Model; modelDetail != nil {
		out.Model = &api.ModelAccessDetail{
			RouteName:      modelDetail.RouteName,
			ConsumerName:   modelDetail.ConsumerName,
			BackendName:    modelDetail.BackendName,
			RequestedModel: modelDetail.RequestedModel,
			UpstreamModel:  modelDetail.UpstreamModel,
			InputTokens:    modelDetail.InputTokens,
			OutputTokens:   modelDetail.OutputTokens,
			Interrupted:    modelDetail.Interrupted,
			Reason:         modelDetail.Reason,
			Fallback:       modelDetail.Fallback,
			AttemptCount:   modelDetail.AttemptCount,
		}
	}

	if mcpDetail := record.MCP; mcpDetail != nil {
		out.MCP = &api.MCPAccessDetail{
			RouteName:    mcpDetail.RouteName,
			ConsumerName: mcpDetail.ConsumerName,
			BackendName:  mcpDetail.BackendName,
			MCPMethod:    mcpDetail.MCPMethod,
			MCPName:      mcpDetail.MCPName,
			Interrupted:  mcpDetail.Interrupted,
			Reason:       mcpDetail.Reason,
		}
	}

	return out
}

func toAccessLogStats(stats accesslog.Stats) *api.AccessLogStats {
	out := &api.AccessLogStats{
		RequestCount:     stats.Requests,
		Response4xxCount: stats.Responses4xx,
		Response5xxCount: stats.Responses5xx,
	}
	if stats.Requests != 0 {
		requests := float64(stats.Requests)
		avg := float64(stats.DurationMS) / requests
		r4 := float64(stats.Responses4xx) / requests
		r5 := float64(stats.Responses5xx) / requests
		out.AverageDurationMs = &avg
		out.Response4xxRate = &r4
		out.Response5xxRate = &r5
	}

	if stats.InputSamples != 0 {
		v := stats.InputTokens
		out.InputTokens = &v
	}

	if stats.OutputSamples != 0 {
		v := stats.OutputTokens
		out.OutputTokens = &v
	}

	return out
}

func toMCPUsageStats(stats accesslog.MCPUsageStats) *api.MCPUsageStats {
	out := &api.MCPUsageStats{
		RequestCount:     stats.Requests,
		ErrorCount:       stats.Errors,
		InterruptedCount: stats.Interrupted,
	}
	if stats.Requests != 0 {
		rate := float64(stats.Errors) / float64(stats.Requests)
		out.ErrorRate = &rate
	}

	return out
}
