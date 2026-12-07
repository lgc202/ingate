package server_test

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	kratosmiddleware "github.com/go-kratos/kratos/v3/middleware"

	adminv1 "github.com/lgc202/ingate/api/admin/v1"
	"github.com/lgc202/ingate/internal/adminapi/errno"
	"github.com/lgc202/ingate/internal/adminapi/handler"
	"github.com/lgc202/ingate/internal/adminapi/repository"
	accesslogservice "github.com/lgc202/ingate/internal/adminapi/service/accesslog"
	"github.com/lgc202/ingate/internal/pkg/accesslog"
)

func TestAccessLogQueryHTTP(t *testing.T) {
	const path = "/api/admin/v1/namespaces/team-a/access-logs"
	const requestID = "550e8400-e29b-41d4-a716-446655440000"
	const cursor = "AAABokOBCmBVDoQA4ptB1KcWRGZVRAAA"
	start := time.Date(2026, 12, 5, 0, 0, 0, 0, time.UTC)
	end := start.Add(time.Hour)
	reader := new(accessLogReader)
	allowed := false
	authenticate := func(next kratosmiddleware.Handler) kratosmiddleware.Handler {
		return func(ctx context.Context, request any) (any, error) {
			if !allowed {
				return nil, errno.ErrAuthSessionRequired
			}

			return next(ctx, request)
		}
	}
	logs := handler.NewAccessLog(accesslogservice.New(repository.NewAccessLog(reader)))
	httpServer, _, _ := newTestServersWithHandlers(authenticate, nil, handler.NewNamespace(nil), handler.NewCredential(nil), logs)

	response := requestResource(httpServer, http.MethodGet, path, "")
	requireHTTPStatus(t, response, http.StatusUnauthorized)
	statsPath := "/api/admin/v1/namespaces/team-a/access-log-stats?startTime=2026-12-05T00:00:00Z&endTime=2026-12-05T01:00:00Z"
	response = requestResource(httpServer, http.MethodGet, statsPath, "")
	requireHTTPStatus(t, response, http.StatusUnauthorized)
	if reader.calls != 0 || reader.statsCalls != 0 {
		t.Fatal("unauthenticated query reached the store")
	}

	allowed = true
	response = requestResource(httpServer, http.MethodGet, path+"?startTime=2026-12-05T01:00:00Z&endTime=2026-12-05T00:00:00Z", "")
	requireHTTPStatus(t, response, http.StatusBadRequest)
	if reader.calls != 0 {
		t.Fatal("invalid time range reached the store")
	}

	for _, query := range []string{
		"endTime=0001-01-01T00:00:00Z",
		"startTime=2300-01-01T00:00:00Z",
		"endTime=2299-12-31T23:59:59.999999999Z",
	} {
		response = requestResource(httpServer, http.MethodGet, path+"?"+query, "")
		requireHTTPStatus(t, response, http.StatusBadRequest)
	}

	if reader.calls != 0 {
		t.Fatal("explicit time bound outside the stored range reached the store")
	}

	response = requestResource(httpServer, http.MethodGet, path+"?pageToken=f_________9VDoQA4ptB1KcWRGZVRAAA", "")
	requireHTTPStatus(t, response, http.StatusBadRequest)
	if reader.calls != 0 {
		t.Fatal("cursor with an out-of-range timestamp reached the store")
	}

	query := "?requestId=" + requestID + "&consumerName=team-client&statusCode=200&pageSize=1&pageToken=" + cursor +
		"&startTime=2026-12-05T00:00:00Z&endTime=2026-12-05T01:00:00Z&requestedModel=public&upstreamModel=actual&modelOnly=true"
	reader.records = []accesslog.Record{
		{Entry: accesslog.Entry{RequestID: requestID, StartTime: start}},
		{Entry: accesslog.Entry{StartTime: start.Add(-time.Millisecond)}},
	}

	response = requestResource(httpServer, http.MethodGet, path+query, "")
	requireHTTPStatus(t, response, http.StatusOK)
	var reply adminv1.ListAccessLogsReply
	decodeReply(t, response, &reply)

	want := accesslog.Query{
		Namespace: "team-a", RequestID: requestID, ConsumerName: "team-client", StatusCode: 200,
		RequestedModel: "public", UpstreamModel: "actual", ModelOnly: true,
		StartTime: start, EndTime: end, Limit: 2, BeforeTime: start.Add(time.Minute), BeforeRequestID: requestID,
	}
	if reader.calls != 1 || reader.query != want {
		t.Errorf("store calls = %d, query = %+v, want one call with %+v", reader.calls, reader.query, want)
	}

	if logs := reply.GetAccessLogs(); len(logs) != 1 || logs[0].GetRequestId() != requestID ||
		reply.GetNextPageToken() != "AAABokOAIABVDoQA4ptB1KcWRGZVRAAA" {
		t.Errorf("ListAccessLogs reply = %v, want the first record and corresponding cursor", &reply)
	}

	response = requestResource(httpServer, http.MethodGet, path, "")
	requireHTTPStatus(t, response, http.StatusOK)
	if want := (accesslog.Query{Namespace: "team-a", Limit: 21}); reader.calls != 2 || reader.query != want {
		t.Errorf("default list query = %+v after %d calls, want %+v after two calls", reader.query, reader.calls, want)
	}

	for _, conflict := range []string{
		"modelOnly=true&mcpOnly=true",
		"requestedModel=public&mcpMethod=tools/call",
		"modelOnly=true&mcpName=get_weather",
	} {
		response = requestResource(httpServer, http.MethodGet, path+"?"+conflict, "")
		requireHTTPStatus(t, response, http.StatusBadRequest)
	}

	if reader.calls != 2 {
		t.Fatal("conflicting model and MCP filters reached the store")
	}

	reader.records = []accesslog.Record{{
		Entry: accesslog.Entry{RequestID: requestID, StartTime: start, Method: http.MethodPost, Path: "/mcp", StatusCode: 200},
		MCP: &accesslog.MCP{
			RouteName: "team-a/tools", ConsumerName: "team-client", BackendName: "team-a/tools-network",
			MCPMethod: "tools/call", MCPName: "get_weather", Reason: "MCP_FORBIDDEN",
		},
	}}
	mcpQuery := "?consumerName=team-client&mcpOnly=true&mcpMethod=tools/call&mcpName=get_weather&pageSize=10"
	response = requestResource(httpServer, http.MethodGet, path+mcpQuery, "")
	requireHTTPStatus(t, response, http.StatusOK)
	var mcpReply adminv1.ListAccessLogsReply
	decodeReply(t, response, &mcpReply)

	wantMCP := accesslog.Query{
		Namespace: "team-a", ConsumerName: "team-client",
		MCPOnly: true, MCPMethod: "tools/call", MCPName: "get_weather", Limit: 11,
	}
	if reader.calls != 3 || reader.query != wantMCP {
		t.Errorf("MCP list query = %+v after %d calls, want %+v", reader.query, reader.calls, wantMCP)
	}

	if logs := mcpReply.GetAccessLogs(); len(logs) != 1 || logs[0].GetMcp().GetMcpMethod() != "tools/call" ||
		logs[0].GetMcp().GetMcpName() != "get_weather" || logs[0].GetMcp().GetConsumerName() != "team-client" ||
		logs[0].GetMcp().GetReason() != "MCP_FORBIDDEN" {
		t.Errorf("ListAccessLogs MCP reply = %v, want MCP detail populated", &mcpReply)
	}

	response = requestResource(httpServer, http.MethodGet, statsPath, "")
	requireHTTPStatus(t, response, http.StatusOK)
	var stats adminv1.GetAccessLogStatsReply
	decodeReply(t, response, &stats)

	wantStats := accesslog.StatsQuery{Namespace: "team-a", StartTime: start, EndTime: end, Granularity: "minute"}
	if reader.statsCalls != 1 || reader.statsQuery != wantStats {
		t.Errorf("stats query = %+v after %d calls, want %+v after one call", reader.statsQuery, reader.statsCalls, wantStats)
	}

	if stats.GetTotals() == nil || stats.GetTotals().GetRequestCount() != 0 || stats.GetTotals().InputTokens != nil {
		t.Errorf("empty stats reply = %v, want zero requests and unknown tokens", &stats)
	}
}

func TestModelUsageHTTP(t *testing.T) {
	const path = "/api/admin/v1/namespaces/team-a/model-usage?startTime=2026-12-05T00:00:00Z&endTime=2026-12-05T01:00:00Z"
	reader := new(accessLogReader)
	allowed := false
	authenticate := func(next kratosmiddleware.Handler) kratosmiddleware.Handler {
		return func(ctx context.Context, request any) (any, error) {
			if !allowed {
				return nil, errno.ErrAuthSessionRequired
			}

			return next(ctx, request)
		}
	}
	logs := handler.NewAccessLog(accesslogservice.New(repository.NewAccessLog(reader)))
	httpServer, _, _ := newTestServersWithHandlers(authenticate, nil, handler.NewNamespace(nil), handler.NewCredential(nil), logs)

	response := requestResource(httpServer, http.MethodGet, path+"&groupBy=requested_model", "")
	requireHTTPStatus(t, response, http.StatusUnauthorized)

	allowed = true
	response = requestResource(httpServer, http.MethodGet, path+"&groupBy=namespace", "")
	requireHTTPStatus(t, response, http.StatusBadRequest)
	if reader.usageQuery != (accesslog.ModelUsageQuery{}) {
		t.Fatal("invalid query reached the store")
	}

	response = requestResource(httpServer, http.MethodGet, path+"&groupBy=requested_model", "")
	requireHTTPStatus(t, response, http.StatusOK)
	var reply adminv1.ListModelUsageReply
	decodeReply(t, response, &reply)

	start := time.Date(2026, 12, 5, 0, 0, 0, 0, time.UTC)
	want := accesslog.ModelUsageQuery{
		Namespace: "team-a", GroupBy: "requested_model", StartTime: start, EndTime: start.Add(time.Hour),
	}
	if reader.usageQuery != want {
		t.Errorf("usage query = %+v, want %+v", reader.usageQuery, want)
	}

	groups := reply.GetGroups()
	if len(groups) != 1 || groups[0].GetKey() != "public" || groups[0].InputTokens == nil ||
		groups[0].GetInputTokens() != 0 || groups[0].OutputTokens != nil {
		t.Errorf("model usage groups = %v, want public with zero input and unknown output", groups)
	}
}

func TestAccessLogHTTPWithoutClickHouse(t *testing.T) {
	logs := handler.NewAccessLog(accesslogservice.New(repository.NewAccessLog(nil)))
	pass := func(next kratosmiddleware.Handler) kratosmiddleware.Handler { return next }
	httpServer, _, _ := newTestServersWithHandlers(pass, nil, handler.NewNamespace(nil), handler.NewCredential(nil), logs)

	response := requestResource(httpServer, http.MethodGet, "/api/admin/v1/namespaces/team-a/access-logs", "")
	requireHTTPStatus(t, response, http.StatusServiceUnavailable)

	var body struct {
		Reason string `json:"reason"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}

	if body.Reason != "ACCESS_LOG_UNAVAILABLE" {
		t.Errorf("reason = %q, want ACCESS_LOG_UNAVAILABLE", body.Reason)
	}
}

func TestMCPUsageHTTP(t *testing.T) {
	const (
		statsPath = "/api/admin/v1/namespaces/team-a/mcp-usage-stats?startTime=2026-12-05T00:00:00Z&endTime=2026-12-05T01:00:00Z"
		usagePath = "/api/admin/v1/namespaces/team-a/mcp-usage?startTime=2026-12-05T00:00:00Z&endTime=2026-12-05T01:00:00Z"
	)
	start := time.Date(2026, 12, 5, 0, 0, 0, 0, time.UTC)
	end := start.Add(time.Hour)
	reader := &accessLogReader{
		mcpBuckets: []accesslog.MCPUsageBucket{{
			StartTime: start,
			Stats:     accesslog.MCPUsageStats{Requests: 4, Errors: 1, Interrupted: 1},
		}},
		mcpGroups: []accesslog.MCPUsageGroup{{Key: "get_weather", Requests: 4, Errors: 1, Interrupted: 1}},
	}
	allowed := false
	authenticate := func(next kratosmiddleware.Handler) kratosmiddleware.Handler {
		return func(ctx context.Context, request any) (any, error) {
			if !allowed {
				return nil, errno.ErrAuthSessionRequired
			}

			return next(ctx, request)
		}
	}
	logs := handler.NewAccessLog(accesslogservice.New(repository.NewAccessLog(reader)))
	httpServer, _, _ := newTestServersWithHandlers(authenticate, nil, handler.NewNamespace(nil), handler.NewCredential(nil), logs)

	requireHTTPStatus(t, requestResource(httpServer, http.MethodGet, statsPath, ""), http.StatusUnauthorized)
	requireHTTPStatus(t, requestResource(httpServer, http.MethodGet, usagePath+"&groupBy=mcp_name", ""), http.StatusUnauthorized)

	allowed = true
	requireHTTPStatus(t, requestResource(httpServer, http.MethodGet, usagePath+"&groupBy=namespace", ""), http.StatusBadRequest)
	requireHTTPStatus(t, requestResource(httpServer, http.MethodGet, statsPath+"&granularity=day&timeZone=Invalid/Zone", ""), http.StatusBadRequest)
	if reader.mcpStatsQuery != (accesslog.StatsQuery{}) || reader.mcpUsageQuery != (accesslog.MCPUsageQuery{}) {
		t.Fatal("invalid MCP usage query reached the store")
	}

	response := requestResource(httpServer, http.MethodGet, statsPath+"&granularity=hour", "")
	requireHTTPStatus(t, response, http.StatusOK)
	var statsReply adminv1.GetMCPUsageStatsReply
	decodeReply(t, response, &statsReply)

	wantStats := accesslog.StatsQuery{Namespace: "team-a", StartTime: start, EndTime: end, Granularity: "hour"}
	if reader.mcpStatsQuery != wantStats {
		t.Errorf("MCP stats query = %+v, want %+v", reader.mcpStatsQuery, wantStats)
	}

	if totals := statsReply.GetTotals(); totals.GetRequestCount() != 4 || totals.GetErrorCount() != 1 ||
		totals.GetInterruptedCount() != 1 || totals.ErrorRate == nil || totals.GetErrorRate() != 0.25 {
		t.Errorf("MCP stats totals = %v, want 4 requests, 1 error (0.25), 1 interrupted", totals)
	}

	response = requestResource(httpServer, http.MethodGet, usagePath+"&groupBy=mcp_name", "")
	requireHTTPStatus(t, response, http.StatusOK)
	var usageReply adminv1.ListMCPUsageReply
	decodeReply(t, response, &usageReply)

	wantUsage := accesslog.MCPUsageQuery{Namespace: "team-a", StartTime: start, EndTime: end, GroupBy: "mcp_name"}
	if reader.mcpUsageQuery != wantUsage {
		t.Errorf("MCP usage query = %+v, want %+v", reader.mcpUsageQuery, wantUsage)
	}

	if groups := usageReply.GetGroups(); len(groups) != 1 || groups[0].GetKey() != "get_weather" ||
		groups[0].GetRequestCount() != 4 || groups[0].GetErrorCount() != 1 || groups[0].GetInterruptedCount() != 1 {
		t.Errorf("MCP usage groups = %v, want get_weather with 4/1/1", groups)
	}
}

type accessLogReader struct {
	records       []accesslog.Record
	query         accesslog.Query
	calls         int
	statsQuery    accesslog.StatsQuery
	statsCalls    int
	usageQuery    accesslog.ModelUsageQuery
	mcpBuckets    []accesslog.MCPUsageBucket
	mcpStatsQuery accesslog.StatsQuery
	mcpGroups     []accesslog.MCPUsageGroup
	mcpUsageQuery accesslog.MCPUsageQuery
}

func (r *accessLogReader) List(_ context.Context, query accesslog.Query) ([]accesslog.Record, error) {
	r.calls++
	r.query = query

	return r.records, nil
}

func (r *accessLogReader) Stats(_ context.Context, query accesslog.StatsQuery) ([]accesslog.StatsBucket, error) {
	r.statsCalls++
	r.statsQuery = query

	return nil, nil
}

func (r *accessLogReader) ModelUsage(_ context.Context, query accesslog.ModelUsageQuery) ([]accesslog.ModelUsageGroup, error) {
	r.usageQuery = query

	return []accesslog.ModelUsageGroup{{Key: "public", InputTokens: new(uint64(0))}}, nil
}

func (r *accessLogReader) MCPUsageStats(_ context.Context, query accesslog.StatsQuery) ([]accesslog.MCPUsageBucket, error) {
	r.mcpStatsQuery = query

	return r.mcpBuckets, nil
}

func (r *accessLogReader) MCPUsage(_ context.Context, query accesslog.MCPUsageQuery) ([]accesslog.MCPUsageGroup, error) {
	r.mcpUsageQuery = query

	return r.mcpGroups, nil
}
