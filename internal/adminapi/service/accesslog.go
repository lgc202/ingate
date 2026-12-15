package service

import (
	"cmp"
	"context"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/lgc202/ingate/internal/adminapi/errno"
	"github.com/lgc202/ingate/internal/adminapi/store"
	"github.com/lgc202/ingate/internal/pkg/accesslog"
)

const defaultAccessLogPageSize = 20

// ErrInvalidAccessLogQuery 表示请求 ID、时间或游标不符合访问日志查询契约。
var ErrInvalidAccessLogQuery = errors.New("invalid access log query")

// AccessLog 负责访问记录查询、稳定游标分页与趋势汇总。
type AccessLog struct {
	logs *store.AccessLog
}

// NewAccessLog 创建访问日志查询服务。
func NewAccessLog(logs *store.AccessLog) *AccessLog {
	return &AccessLog{logs: logs}
}

// List 用请求时间和 UUID 继续读取上一页之后的记录。
func (s *AccessLog) List(ctx context.Context, query accesslog.Query, token string) ([]accesslog.Record, string, error) {
	if query.RequestID != "" && !accesslog.ValidRequestID(query.RequestID) {
		return nil, "", mapAccessLogError(ErrInvalidAccessLogQuery)
	}

	if !query.StartTime.IsZero() && !accesslog.ValidQueryTime(query.StartTime) {
		return nil, "", mapAccessLogError(ErrInvalidAccessLogQuery)
	}

	if !query.EndTime.IsZero() && !accesslog.ValidQueryTime(query.EndTime) {
		return nil, "", mapAccessLogError(ErrInvalidAccessLogQuery)
	}

	if !query.StartTime.IsZero() && !query.EndTime.IsZero() && !query.StartTime.Before(query.EndTime) {
		return nil, "", mapAccessLogError(ErrInvalidAccessLogQuery)
	}

	if token != "" {
		cursor, err := base64.RawURLEncoding.DecodeString(token)
		if err != nil || len(cursor) != 8+16 {
			return nil, "", mapAccessLogError(ErrInvalidAccessLogQuery)
		}

		query.BeforeTime = time.UnixMilli(int64(binary.BigEndian.Uint64(cursor[:8]))).UTC()
		if !accesslog.ValidQueryTime(query.BeforeTime) {
			return nil, "", mapAccessLogError(ErrInvalidAccessLogQuery)
		}

		query.BeforeRequestID = uuid.UUID(cursor[8:]).String()
	}

	pageSize := cmp.Or(query.Limit, defaultAccessLogPageSize)
	query.Limit = pageSize + 1
	records, err := s.logs.List(ctx, query)
	if err != nil {
		return nil, "", mapAccessLogError(err)
	}

	if len(records) > pageSize {
		last := records[pageSize-1].Entry
		id, err := uuid.Parse(last.RequestID)
		if err != nil {
			return nil, "", mapAccessLogError(fmt.Errorf("encode access log cursor: %w", err))
		}

		cursor := binary.BigEndian.AppendUint64(nil, uint64(last.StartTime.UnixMilli()))
		cursor = append(cursor, id[:]...)

		return records[:pageSize], base64.RawURLEncoding.EncodeToString(cursor), nil
	}

	return records, "", nil
}

// Stats 读取指定区间的统计桶并汇总计数。
func (s *AccessLog) Stats(ctx context.Context, query accesslog.StatsQuery) ([]accesslog.StatsBucket, accesslog.Stats, error) {
	query, ok := normalizeStatsQuery(query)
	if !ok {
		return nil, accesslog.Stats{}, mapAccessLogError(ErrInvalidAccessLogQuery)
	}

	buckets, err := s.logs.Stats(ctx, query)
	if err != nil {
		return nil, accesslog.Stats{}, mapAccessLogError(err)
	}

	var totals accesslog.Stats
	for _, bucket := range buckets {
		stats := bucket.Stats
		totals.Requests += stats.Requests
		totals.Responses4xx += stats.Responses4xx
		totals.Responses5xx += stats.Responses5xx
		totals.DurationMS += stats.DurationMS
		totals.InputTokens += stats.InputTokens
		totals.InputSamples += stats.InputSamples
		totals.OutputTokens += stats.OutputTokens
		totals.OutputSamples += stats.OutputSamples
	}

	return buckets, totals, nil
}

// ModelUsage 返回指定维度下用量最高的分组。
func (s *AccessLog) ModelUsage(ctx context.Context, query accesslog.ModelUsageQuery) ([]accesslog.ModelUsageGroup, error) {
	if !validMinuteRange(query.StartTime, query.EndTime) || query.EndTime.Sub(query.StartTime) > 31*24*time.Hour {
		return nil, mapAccessLogError(ErrInvalidAccessLogQuery)
	}

	groups, err := s.logs.ModelUsage(ctx, query)

	return groups, mapAccessLogError(err)
}

// MCPUsageStats 读取指定区间的 MCP 统计桶并汇总计数。
func (s *AccessLog) MCPUsageStats(ctx context.Context, query accesslog.StatsQuery) ([]accesslog.MCPUsageBucket, accesslog.MCPUsageStats, error) {
	query, ok := normalizeStatsQuery(query)
	if !ok {
		return nil, accesslog.MCPUsageStats{}, mapAccessLogError(ErrInvalidAccessLogQuery)
	}

	buckets, err := s.logs.MCPUsageStats(ctx, query)
	if err != nil {
		return nil, accesslog.MCPUsageStats{}, mapAccessLogError(err)
	}

	var totals accesslog.MCPUsageStats
	for _, bucket := range buckets {
		totals.Requests += bucket.Stats.Requests
		totals.Errors += bucket.Stats.Errors
		totals.Interrupted += bucket.Stats.Interrupted
	}

	return buckets, totals, nil
}

// MCPUsage 返回指定维度下调用次数最多的 MCP 分组。
func (s *AccessLog) MCPUsage(ctx context.Context, query accesslog.MCPUsageQuery) ([]accesslog.MCPUsageGroup, error) {
	if !validMinuteRange(query.StartTime, query.EndTime) || query.EndTime.Sub(query.StartTime) > 31*24*time.Hour {
		return nil, mapAccessLogError(ErrInvalidAccessLogQuery)
	}

	groups, err := s.logs.MCPUsage(ctx, query)

	return groups, mapAccessLogError(err)
}

func mapAccessLogError(err error) error {
	if err == nil {
		return nil
	}

	switch {
	case errors.Is(err, ErrInvalidAccessLogQuery):
		return errno.InvalidArgument.WithCause(err)
	case errors.Is(err, errno.ErrUnavailable):
		return errno.AccessLogUnavailable.WithCause(err)
	default:
		return errno.Fallback(err)
	}
}

func normalizeStatsQuery(query accesslog.StatsQuery) (accesslog.StatsQuery, bool) {
	if !validMinuteRange(query.StartTime, query.EndTime) {
		return accesslog.StatsQuery{}, false
	}

	query.Granularity = cmp.Or(query.Granularity, "minute")
	if query.Granularity == "day" {
		query.TimeZone = cmp.Or(query.TimeZone, "UTC")
		if _, err := time.LoadLocation(query.TimeZone); err != nil || query.TimeZone == "Local" {
			return accesslog.StatsQuery{}, false
		}
	}

	return query, true
}

func validMinuteRange(start, end time.Time) bool {
	return accesslog.ValidQueryTime(start) && accesslog.ValidQueryTime(end) &&
		start.Before(end) && start.Equal(start.Truncate(time.Minute)) && end.Equal(end.Truncate(time.Minute))
}
