package handler

import (
	"cmp"
	"context"
	"errors"

	"google.golang.org/protobuf/types/known/timestamppb"

	adminv1 "github.com/lgc202/ingate/api/admin/v1"
	"github.com/lgc202/ingate/internal/adminapi/errno"
	accesslogservice "github.com/lgc202/ingate/internal/adminapi/service/accesslog"
	"github.com/lgc202/ingate/internal/pkg/accesslog"
)

const defaultAccessLogPageSize = 20

// AccessLogHandler 适配访问记录的管理 HTTP 和 gRPC 接口。
type AccessLogHandler struct {
	adminv1.UnimplementedAccessLogServiceServer
	service *accesslogservice.Service
}

var (
	_ adminv1.AccessLogServiceServer     = (*AccessLogHandler)(nil)
	_ adminv1.AccessLogServiceHTTPServer = (*AccessLogHandler)(nil)
)

// NewAccessLog 装配访问记录查询入口。
func NewAccessLog(service *accesslogservice.Service) *AccessLogHandler {
	return &AccessLogHandler{service: service}
}

// ListAccessLogs 返回指定命名空间的一页公网访问记录。
func (h *AccessLogHandler) ListAccessLogs(
	ctx context.Context,
	request *adminv1.ListAccessLogsRequest,
) (*adminv1.ListAccessLogsReply, error) {
	query := accesslog.Query{
		Namespace: request.GetNamespace(), RequestID: request.GetRequestId(),
		ConsumerName: request.GetConsumerName(), StatusCode: request.GetStatusCode(),
		RequestedModel: request.GetRequestedModel(), UpstreamModel: request.GetUpstreamModel(),
		ModelOnly: request.GetModelOnly(),
		MCPOnly:   request.GetMcpOnly(), MCPMethod: request.GetMcpMethod(), MCPName: request.GetMcpName(),
		Limit: int(cmp.Or(request.GetPageSize(), defaultAccessLogPageSize)),
	}
	if start := request.GetStartTime(); start != nil {
		if err := start.CheckValid(); err != nil {
			return nil, errno.ErrInvalidArgument.WithCause(err)
		}

		query.StartTime = start.AsTime()
		if !accesslog.ValidQueryTime(query.StartTime) {
			return nil, errno.ErrInvalidArgument
		}
	}

	if end := request.GetEndTime(); end != nil {
		if err := end.CheckValid(); err != nil {
			return nil, errno.ErrInvalidArgument.WithCause(err)
		}

		query.EndTime = end.AsTime()
		if !accesslog.ValidQueryTime(query.EndTime) {
			return nil, errno.ErrInvalidArgument
		}
	}

	records, next, err := h.service.List(ctx, query, request.GetPageToken())
	if err != nil {
		return nil, toAccessLogError(err)
	}

	reply := &adminv1.ListAccessLogsReply{NextPageToken: next}
	for _, record := range records {
		reply.AccessLogs = append(reply.AccessLogs, accessLogToProto(record))
	}

	return reply, nil
}

// GetAccessLogStats 返回指定命名空间的趋势和区间汇总。
func (h *AccessLogHandler) GetAccessLogStats(
	ctx context.Context,
	request *adminv1.GetAccessLogStatsRequest,
) (*adminv1.GetAccessLogStatsReply, error) {
	if err := request.GetStartTime().CheckValid(); err != nil {
		return nil, errno.ErrInvalidArgument.WithCause(err)
	}

	if err := request.GetEndTime().CheckValid(); err != nil {
		return nil, errno.ErrInvalidArgument.WithCause(err)
	}

	buckets, totals, err := h.service.Stats(ctx, accesslog.StatsQuery{
		Namespace: request.GetNamespace(), StartTime: request.GetStartTime().AsTime(),
		EndTime: request.GetEndTime().AsTime(), Granularity: request.GetGranularity(), TimeZone: request.GetTimeZone(),
	})
	if err != nil {
		return nil, toAccessLogError(err)
	}

	reply := &adminv1.GetAccessLogStatsReply{Totals: accessLogStatsToProto(totals)}
	for _, bucket := range buckets {
		reply.Buckets = append(reply.Buckets, &adminv1.AccessLogStatsBucket{
			StartTime: timestamppb.New(bucket.StartTime),
			Stats:     accessLogStatsToProto(bucket.Stats),
		})
	}

	return reply, nil
}

// ListModelUsage 返回指定命名空间的模型用量分组。
func (h *AccessLogHandler) ListModelUsage(
	ctx context.Context,
	request *adminv1.ListModelUsageRequest,
) (*adminv1.ListModelUsageReply, error) {
	if err := request.GetStartTime().CheckValid(); err != nil {
		return nil, errno.ErrInvalidArgument.WithCause(err)
	}

	if err := request.GetEndTime().CheckValid(); err != nil {
		return nil, errno.ErrInvalidArgument.WithCause(err)
	}

	groups, err := h.service.ModelUsage(ctx, accesslog.ModelUsageQuery{
		Namespace: request.GetNamespace(), StartTime: request.GetStartTime().AsTime(),
		EndTime: request.GetEndTime().AsTime(), GroupBy: request.GetGroupBy(),
	})
	if err != nil {
		return nil, toAccessLogError(err)
	}

	reply := &adminv1.ListModelUsageReply{Groups: make([]*adminv1.ModelUsageGroup, 0, len(groups))}
	for _, group := range groups {
		reply.Groups = append(reply.Groups, &adminv1.ModelUsageGroup{
			Key: group.Key, InputTokens: group.InputTokens, OutputTokens: group.OutputTokens,
		})
	}

	return reply, nil
}

// GetMCPUsageStats 返回指定命名空间的 MCP 调用趋势和区间汇总。
func (h *AccessLogHandler) GetMCPUsageStats(
	ctx context.Context,
	request *adminv1.GetMCPUsageStatsRequest,
) (*adminv1.GetMCPUsageStatsReply, error) {
	if err := request.GetStartTime().CheckValid(); err != nil {
		return nil, errno.ErrInvalidArgument.WithCause(err)
	}

	if err := request.GetEndTime().CheckValid(); err != nil {
		return nil, errno.ErrInvalidArgument.WithCause(err)
	}

	buckets, totals, err := h.service.MCPUsageStats(ctx, accesslog.StatsQuery{
		Namespace: request.GetNamespace(), StartTime: request.GetStartTime().AsTime(),
		EndTime: request.GetEndTime().AsTime(), Granularity: request.GetGranularity(), TimeZone: request.GetTimeZone(),
	})
	if err != nil {
		return nil, toAccessLogError(err)
	}

	reply := &adminv1.GetMCPUsageStatsReply{Totals: mcpUsageStatsToProto(totals)}
	for _, bucket := range buckets {
		reply.Buckets = append(reply.Buckets, &adminv1.MCPUsageStatsBucket{
			StartTime: timestamppb.New(bucket.StartTime),
			Stats:     mcpUsageStatsToProto(bucket.Stats),
		})
	}

	return reply, nil
}

// ListMCPUsage 返回指定命名空间的 MCP 调用分布。
func (h *AccessLogHandler) ListMCPUsage(
	ctx context.Context,
	request *adminv1.ListMCPUsageRequest,
) (*adminv1.ListMCPUsageReply, error) {
	if err := request.GetStartTime().CheckValid(); err != nil {
		return nil, errno.ErrInvalidArgument.WithCause(err)
	}

	if err := request.GetEndTime().CheckValid(); err != nil {
		return nil, errno.ErrInvalidArgument.WithCause(err)
	}

	groups, err := h.service.MCPUsage(ctx, accesslog.MCPUsageQuery{
		Namespace: request.GetNamespace(), StartTime: request.GetStartTime().AsTime(),
		EndTime: request.GetEndTime().AsTime(), GroupBy: request.GetGroupBy(),
	})
	if err != nil {
		return nil, toAccessLogError(err)
	}

	reply := &adminv1.ListMCPUsageReply{Groups: make([]*adminv1.MCPUsageGroup, 0, len(groups))}
	for _, group := range groups {
		reply.Groups = append(reply.Groups, &adminv1.MCPUsageGroup{
			Key: group.Key, RequestCount: group.Requests, ErrorCount: group.Errors, InterruptedCount: group.Interrupted,
		})
	}

	return reply, nil
}

func accessLogToProto(record accesslog.Record) *adminv1.AccessLog {
	entry := record.Entry
	log := &adminv1.AccessLog{
		RequestId: entry.RequestID, StartTime: timestamppb.New(entry.StartTime),
		DurationMs: entry.DurationMS, Method: entry.Method, Path: entry.Path,
		RouteName: entry.RouteName, UpstreamCluster: entry.UpstreamCluster,
		StatusCode: entry.StatusCode, ResponseDetail: entry.ResponseDetail, RateLimitRule: entry.RateLimitRule,
	}
	model := record.Model
	if model != nil {
		log.Model = &adminv1.ModelAccessDetail{
			RouteName: model.RouteName, ConsumerName: model.ConsumerName, BackendName: model.BackendName,
			RequestedModel: model.RequestedModel, UpstreamModel: model.UpstreamModel,
			InputTokens: model.InputTokens, OutputTokens: model.OutputTokens,
			Interrupted: model.Interrupted, Reason: model.Reason,
		}
	}

	mcp := record.MCP
	if mcp != nil {
		log.Mcp = &adminv1.MCPAccessDetail{
			RouteName: mcp.RouteName, ConsumerName: mcp.ConsumerName, BackendName: mcp.BackendName,
			McpMethod: mcp.MCPMethod, McpName: mcp.MCPName,
			Interrupted: mcp.Interrupted, Reason: mcp.Reason,
		}
	}

	return log
}

func accessLogStatsToProto(stats accesslog.Stats) *adminv1.AccessLogStats {
	reply := &adminv1.AccessLogStats{
		RequestCount: stats.Requests, Response_4XxCount: stats.Responses4xx, Response_5XxCount: stats.Responses5xx,
	}
	if stats.Requests != 0 {
		requests := float64(stats.Requests)
		reply.AverageDurationMs = new(float64(stats.DurationMS) / requests)
		reply.Response_4XxRate = new(float64(stats.Responses4xx) / requests)
		reply.Response_5XxRate = new(float64(stats.Responses5xx) / requests)
	}

	if stats.InputSamples != 0 {
		reply.InputTokens = new(stats.InputTokens)
	}

	if stats.OutputSamples != 0 {
		reply.OutputTokens = new(stats.OutputTokens)
	}

	return reply
}

func mcpUsageStatsToProto(stats accesslog.MCPUsageStats) *adminv1.MCPUsageStats {
	reply := &adminv1.MCPUsageStats{
		RequestCount: stats.Requests, ErrorCount: stats.Errors, InterruptedCount: stats.Interrupted,
	}
	if stats.Requests != 0 {
		reply.ErrorRate = new(float64(stats.Errors) / float64(stats.Requests))
	}

	return reply
}

func toAccessLogError(err error) error {
	switch {
	case errors.Is(err, accesslogservice.ErrInvalidQuery):
		return errno.ErrInvalidArgument.WithCause(err)
	case errors.Is(err, accesslogservice.ErrUnavailable):
		return errno.ErrAccessLogUnavailable.WithCause(err)
	default:
		return errno.Fallback(err)
	}
}
