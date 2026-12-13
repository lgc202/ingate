//go:build integration

package integration

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	envoytypev3 "github.com/envoyproxy/go-control-plane/envoy/config/core/v3"
	envoylogv3 "github.com/envoyproxy/go-control-plane/envoy/data/accesslog/v3"
	envoyalsv3 "github.com/envoyproxy/go-control-plane/envoy/service/accesslog/v3"
	"github.com/google/uuid"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/protobuf/types/known/structpb"
	"google.golang.org/protobuf/types/known/timestamppb"
	"google.golang.org/protobuf/types/known/wrapperspb"

	alsv1 "github.com/lgc202/ingate/api/als/v1"
	"github.com/lgc202/ingate/internal/als"
	"github.com/lgc202/ingate/internal/pkg/accesslog"
	accesslogstore "github.com/lgc202/ingate/internal/pkg/accesslog/store"
	"github.com/lgc202/ingate/internal/pkg/clickhouse"
	pkgconf "github.com/lgc202/ingate/internal/pkg/conf"
	"github.com/lgc202/ingate/internal/sinkworker"
)

func TestLogDelivery(t *testing.T) {
	kafkaAddr, databaseAddr, redisAddr := os.Getenv("INGATE_LOG_TEST_KAFKA"),
		os.Getenv("INGATE_LOG_TEST_CLICKHOUSE"), os.Getenv("INGATE_LOG_TEST_REDIS")
	if kafkaAddr == "" || databaseAddr == "" || redisAddr == "" {
		t.Skip("set INGATE_LOG_TEST_KAFKA, INGATE_LOG_TEST_CLICKHOUSE and INGATE_LOG_TEST_REDIS to disposable services")
	}

	dir, err := os.MkdirTemp("/tmp", "ingate-log-it-")
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() {
		if err := os.RemoveAll(dir); err != nil {
			t.Error(err)
		}
	})

	socket := filepath.Join(dir, "als.sock")
	alsConfig := fmt.Sprintf("socket: %q\nqueue_path: %q\nqueue_bytes: \"1048576\"\nkafka: {brokers: [%q]}\n",
		socket, filepath.Join(dir, "queue"), kafkaAddr)
	workerConfig := fmt.Sprintf("kafka: {brokers: [%q]}\nclickhouse: {addresses: [%q], database: ingate, username: ingate_writer, password: %q}\n"+
		"redis: {addrs: [%q], ping_timeout: 3s}\ndedup_ttl: 900s\n", kafkaAddr, databaseAddr, os.Getenv("INGATE_LOG_TEST_WRITER_PASSWORD"), redisAddr)
	startLogComponent(t, filepath.Join(dir, "als.yaml"), alsConfig, als.Run)
	startLogComponent(t, filepath.Join(dir, "worker.yaml"), workerConfig, sinkworker.Run)

	waitForLogs(t, func() (bool, error) {
		connection, err := net.DialTimeout("unix", socket, 100*time.Millisecond)
		if err != nil {
			return false, err
		}

		return true, connection.Close()
	})
	client, err := grpc.NewClient("unix://"+socket, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() {
		if err := client.Close(); err != nil {
			t.Error(err)
		}
	})

	connection, err := clickhouse.Open(&pkgconf.ClickHouse{
		Addresses: []string{databaseAddr}, Database: "ingate", Username: "ingate_reader",
		Password: os.Getenv("INGATE_LOG_TEST_READER_PASSWORD"),
	})
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() {
		if err := connection.Close(); err != nil {
			t.Error(err)
		}
	})

	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()

	namespace := "test-" + uuid.NewString()
	requestID := uuid.NewString()
	zone, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Fatal(err)
	}

	now := time.Now().In(zone)
	midnight := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, zone)
	start := midnight.Add(time.Millisecond).UTC()
	query := accesslog.StatsQuery{
		Namespace: namespace, StartTime: start.Truncate(time.Minute), EndTime: start.Truncate(time.Minute).Add(time.Minute),
	}
	reader := accesslogstore.NewReader(connection)
	reporter := alsv1.NewModelLogServiceClient(client)
	model := &alsv1.ReportModelLogsRequest{Logs: []*alsv1.ModelLog{{
		RequestId: requestID, Namespace: namespace, StartTime: timestamppb.New(start),
		ConsumerName: "test-client", RequestedModel: "demo-chat", UpstreamModel: "mock-chat",
		InputTokens: new(uint64(120)), OutputTokens: new(uint64(0)),
	}}}
	if _, err := reporter.ReportModelLogs(ctx, model); err != nil {
		t.Fatal(err)
	}

	// 先观察模型用量，再重发同一条消息，验证跨批去重。
	waitForLogs(t, func() (bool, error) {
		buckets, err := reader.Stats(ctx, query)

		return len(buckets) == 1 && buckets[0].Stats.InputTokens == 120, err
	})
	if _, err := reporter.ReportModelLogs(ctx, model); err != nil {
		t.Fatal(err)
	}

	sendEnvoyAccess(t, ctx, client, namespace, requestID, start, 200)
	var entries []accesslog.Record
	waitForLogs(t, func() (bool, error) {
		var err error
		entries, err = reader.List(ctx, accesslog.Query{
			Namespace: namespace, ConsumerName: "test-client", StatusCode: 200,
			StartTime: query.StartTime, EndTime: query.EndTime, Limit: 5,
		})

		return len(entries) == 1, err
	})
	if entries[0].Model == nil || entries[0].Model.InputTokens == nil || *entries[0].Model.InputTokens != 120 ||
		entries[0].Entry.Path != "/v1/responses" || !entries[0].Entry.StartTime.Equal(start) || entries[0].Entry.RateLimitRule != "" {
		t.Fatalf("unexpected associated access log: %+v", entries[0])
	}

	limitedID := uuid.NewString()
	sendEnvoyAccess(t, ctx, client, namespace, limitedID, start.Add(2*time.Minute), 429)
	waitForLogs(t, func() (bool, error) {
		records, err := reader.List(ctx, accesslog.Query{
			Namespace: namespace, RequestID: limitedID, StatusCode: 429, Limit: 1,
		})
		if len(records) != 1 {
			return false, err
		}

		entry := records[0].Entry
		if entry.ResponseDetail != "request_rate_limited" || entry.RateLimitRule != "burst-rps" {
			t.Fatalf("rate-limited log = %+v, want raw response detail and structured rule", entry)
		}

		return true, err
	})

	otherNamespace := "test-" + uuid.NewString()
	otherModel := &alsv1.ModelLog{
		RequestId: requestID, Namespace: otherNamespace, StartTime: timestamppb.New(start),
		ConsumerName: "other-client", RequestedModel: "foreign", UpstreamModel: "foreign-provider",
		InputTokens: new(uint64(9)),
	}
	if _, err := reporter.ReportModelLogs(ctx, &alsv1.ReportModelLogsRequest{Logs: []*alsv1.ModelLog{otherModel}}); err != nil {
		t.Fatal(err)
	}

	sendEnvoyAccess(t, ctx, client, otherNamespace, requestID, start, 503)
	waitForLogs(t, func() (bool, error) {
		rows, err := reader.List(ctx, accesslog.Query{
			Namespace: otherNamespace, RequestedModel: "foreign", StatusCode: 503, Limit: 1,
		})

		return len(rows) == 1 && rows[0].Model != nil && rows[0].Model.RequestedModel == "foreign", err
	})

	for _, tt := range []struct {
		name  string
		query accesslog.Query
	}{
		{name: "other caller", query: accesslog.Query{ConsumerName: "other-client"}},
		{name: "other status", query: accesslog.Query{StatusCode: 401}},
		{name: "matching model with wrong entrance status", query: accesslog.Query{RequestedModel: "demo-chat", StatusCode: 401}},
		{name: "other requested model", query: accesslog.Query{RequestedModel: "other"}},
		{name: "other upstream model", query: accesslog.Query{UpstreamModel: "other"}},
		{name: "matching model in other namespace", query: accesslog.Query{RequestedModel: "foreign"}},
		{name: "exclusive start after event", query: accesslog.Query{StartTime: start.Add(time.Nanosecond)}},
		{name: "exclusive end at event", query: accesslog.Query{EndTime: start}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			tt.query.Namespace, tt.query.RequestID, tt.query.Limit = namespace, requestID, 1
			rows, err := reader.List(ctx, tt.query)
			if err != nil || len(rows) != 0 {
				t.Errorf("matching records = %d, error = %v, want 0 and nil", len(rows), err)
			}
		})
	}

	within, err := reader.List(ctx, accesslog.Query{
		Namespace: namespace, Limit: 1, StartTime: start, EndTime: start.Add(time.Nanosecond),
		ModelOnly: true, RequestedModel: "demo-chat", UpstreamModel: "mock-chat",
	})
	if err != nil || len(within) != 1 || within[0].Entry.RequestID != requestID {
		t.Fatalf("sub-millisecond interval = %v, %v, want %s", within, err, requestID)
	}

	buckets, err := reader.Stats(ctx, query)
	if err != nil {
		t.Fatal(err)
	}

	if len(buckets) != 1 || buckets[0].Stats.Requests != 1 || buckets[0].Stats.InputTokens != 120 ||
		buckets[0].Stats.InputSamples != 1 || buckets[0].Stats.OutputSamples != 1 {
		t.Fatalf("unexpected usage after duplicate delivery: %+v", buckets)
	}

	groups, err := reader.ModelUsage(ctx, accesslog.ModelUsageQuery{
		Namespace: namespace, StartTime: query.StartTime, EndTime: query.EndTime, GroupBy: "requested_model",
	})
	if err != nil || len(groups) != 1 || groups[0].Key != "demo-chat" || groups[0].InputTokens == nil ||
		*groups[0].InputTokens != 120 || groups[0].OutputTokens == nil || *groups[0].OutputTokens != 0 {
		t.Fatalf("requested model usage = %v, %v, want demo-chat with 120 input / 0 output", groups, err)
	}

	previousID := uuid.NewString()
	sendEnvoyAccess(t, ctx, client, namespace, previousID, midnight.Add(-time.Millisecond), 200)
	day := accesslog.StatsQuery{
		Namespace: namespace, StartTime: midnight.Add(-time.Minute), EndTime: midnight.Add(time.Minute),
		Granularity: "day", TimeZone: "Asia/Shanghai",
	}
	waitForLogs(t, func() (bool, error) {
		rows, err := reader.List(ctx, accesslog.Query{Namespace: namespace, RequestID: previousID, Limit: 1})

		return len(rows) == 1, err
	})
	models, err := reader.List(ctx, accesslog.Query{
		Namespace: namespace, StartTime: day.StartTime, EndTime: day.EndTime, Limit: 5, ModelOnly: true,
	})
	if err != nil || len(models) != 1 || models[0].Entry.RequestID != requestID {
		t.Fatalf("model-only requests = %v, %v, want only %s", models, err, requestID)
	}

	daily, err := reader.Stats(ctx, day)
	if err != nil {
		t.Fatal(err)
	}

	if len(daily) != 2 || !daily[0].StartTime.Equal(midnight.AddDate(0, 0, -1)) ||
		!daily[1].StartTime.Equal(midnight) || daily[0].Stats.Requests != 1 || daily[1].Stats != buckets[0].Stats {
		t.Fatalf("daily usage = %+v, want one request on each side of %s", daily, midnight)
	}

	t.Run("model candidates without an entrance", func(t *testing.T) {
		logs := make([]*alsv1.ModelLog, accesslog.MaxBatchSize)
		for i := range logs {
			logs[i] = &alsv1.ModelLog{
				Namespace: namespace, RequestId: uuid.NewString(),
				StartTime:      timestamppb.New(start.Add(time.Duration(i+1) * time.Millisecond)),
				RequestedModel: "demo-chat",
			}
		}

		if _, err := reporter.ReportModelLogs(ctx, &alsv1.ReportModelLogsRequest{Logs: logs}); err != nil {
			t.Fatal(err)
		}

		waitForLogs(t, func() (bool, error) {
			var count uint64
			err := connection.QueryRow(ctx, "SELECT count() FROM access_log_events WHERE namespace = ? AND event_type = 'model_log'", namespace).Scan(&count)

			return count == uint64(len(logs)+1), err
		})

		rows, err := reader.List(ctx, accesslog.Query{Namespace: namespace, RequestedModel: "demo-chat", Limit: 1})
		if err != nil || len(rows) != 1 || rows[0].Entry.RequestID != requestID {
			t.Fatalf("model query returned %v, %v, want only the older request with an entrance", rows, err)
		}
	})

	t.Run("distinct pages at the same millisecond", func(t *testing.T) {
		sameTimeID := uuid.NewString()
		sendEnvoyAccess(t, ctx, client, namespace, sameTimeID, start, 200)

		page := accesslog.Query{Namespace: namespace, StartTime: start, EndTime: start.Add(time.Millisecond), Limit: 2}
		waitForLogs(t, func() (bool, error) {
			rows, err := reader.List(ctx, page)

			return len(rows) == 2, err
		})

		page.Limit = 1
		first, err := reader.List(ctx, page)
		if err != nil || len(first) != 1 {
			t.Fatalf("first page = %v, %v, want one request", first, err)
		}

		page.BeforeTime = first[0].Entry.StartTime
		page.BeforeRequestID = first[0].Entry.RequestID
		second, err := reader.List(ctx, page)
		if err != nil || len(second) != 1 {
			t.Fatalf("second page = %v, %v, want one different request", second, err)
		}

		want := requestID
		if page.BeforeRequestID == requestID {
			want = sameTimeID
		}

		if second[0].Entry.RequestID != want || !second[0].Entry.StartTime.Equal(start) {
			t.Errorf("second page = %+v, want request %s at %s", second[0].Entry, want, start)
		}
	})

	t.Run("MCP access logs", func(t *testing.T) {
		mcpID := uuid.NewString()
		mcpStart := start.Add(2 * time.Millisecond)
		mcpReporter := alsv1.NewMCPLogServiceClient(client)
		mcpReq := &alsv1.ReportMCPLogsRequest{Logs: []*alsv1.MCPLog{{
			RequestId: mcpID, Namespace: namespace, StartTime: timestamppb.New(mcpStart),
			RouteName: namespace + "/tools", ConsumerName: "mcp-client", BackendName: namespace + "/tools-network",
			McpMethod: "tools/call", McpName: "get_weather", Reason: "MCP_FORBIDDEN", StatusCode: 403,
		}}}
		if _, err := mcpReporter.ReportMCPLogs(ctx, mcpReq); err != nil {
			t.Fatal(err)
		}

		sendEnvoyAccess(t, ctx, client, namespace, mcpID, mcpStart, 403)
		var rows []accesslog.Record
		waitForLogs(t, func() (bool, error) {
			var err error
			rows, err = reader.List(ctx, accesslog.Query{
				Namespace: namespace, MCPOnly: true, MCPMethod: "tools/call", MCPName: "get_weather",
				ConsumerName: "mcp-client", StatusCode: 403, Limit: 5,
			})

			return len(rows) == 1, err
		})
		if rows[0].Entry.RequestID != mcpID || rows[0].Model != nil || rows[0].MCP == nil ||
			rows[0].MCP.MCPMethod != "tools/call" || rows[0].MCP.MCPName != "get_weather" ||
			rows[0].MCP.ConsumerName != "mcp-client" || rows[0].MCP.Reason != "MCP_FORBIDDEN" {
			t.Fatalf("unexpected MCP access log: %+v", rows[0])
		}

		byConsumer, err := reader.List(ctx, accesslog.Query{
			Namespace: namespace, ConsumerName: "mcp-client", Limit: 5,
		})
		if err != nil || len(byConsumer) != 1 || byConsumer[0].Entry.RequestID != mcpID {
			t.Fatalf("consumer-only query = %v, %v, want MCP request %s", byConsumer, err, mcpID)
		}

		mismatch, err := reader.List(ctx, accesslog.Query{
			Namespace: namespace, MCPOnly: true, MCPName: "other_tool", Limit: 5,
		})
		if err != nil || len(mismatch) != 0 {
			t.Fatalf("mismatched MCP query = %v, %v, want 0", mismatch, err)
		}

		mcpBuckets, err := reader.MCPUsageStats(ctx, query)
		if err != nil || len(mcpBuckets) != 1 || mcpBuckets[0].Stats.Requests != 1 ||
			mcpBuckets[0].Stats.Errors != 1 || mcpBuckets[0].Stats.Interrupted != 0 {
			t.Fatalf("MCP usage stats = %+v, %v, want 1 request and 1 error", mcpBuckets, err)
		}

		mcpGroups, err := reader.MCPUsage(ctx, accesslog.MCPUsageQuery{
			Namespace: namespace, StartTime: query.StartTime, EndTime: query.EndTime, GroupBy: "mcp_name",
		})
		if err != nil || len(mcpGroups) != 1 || mcpGroups[0].Key != "get_weather" ||
			mcpGroups[0].Requests != 1 || mcpGroups[0].Errors != 1 {
			t.Fatalf("MCP usage groups = %+v, %v, want get_weather with 1 request and 1 error", mcpGroups, err)
		}
	})
}

func startLogComponent(t *testing.T, path, config string, run func(context.Context, string) error) {
	t.Helper()

	if err := os.WriteFile(path, []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- run(ctx, path) }()

	t.Cleanup(func() {
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Errorf("run %s: %v", filepath.Base(path), err)
			}
		case <-time.After(10 * time.Second):
			t.Errorf("%s did not stop", filepath.Base(path))
		}
	})
}

func waitForLogs(t *testing.T, check func() (bool, error)) {
	t.Helper()

	deadline := time.Now().Add(25 * time.Second)
	for {
		ready, err := check()
		if ready && err == nil {
			return
		}

		if time.Now().After(deadline) {
			t.Fatalf("access log condition timed out: %v", err)
		}

		time.Sleep(100 * time.Millisecond)
	}
}

func sendEnvoyAccess(
	t *testing.T,
	ctx context.Context,
	client *grpc.ClientConn,
	namespace, requestID string,
	start time.Time,
	status uint32,
) {
	t.Helper()

	stream, err := client.NewStream(ctx, &grpc.StreamDesc{ClientStreams: true, ServerStreams: true},
		envoyalsv3.AccessLogService_StreamAccessLogs_FullMethodName)
	if err != nil {
		t.Fatal(err)
	}

	log := &envoylogv3.HTTPAccessLogEntry{
		CommonProperties: &envoylogv3.AccessLogCommon{
			StartTime: timestamppb.New(start), RouteName: "ai/ingress/gateway/" + namespace + "/public/8080/v1/responses",
		},
		Request: &envoylogv3.HTTPRequestProperties{
			RequestId: requestID, RequestMethod: envoytypev3.RequestMethod_POST, Path: "/v1/responses?key=private",
		},
		Response: &envoylogv3.HTTPResponseProperties{ResponseCode: wrapperspb.UInt32(status)},
	}
	if status == 429 {
		log.CommonProperties.Metadata = &envoytypev3.Metadata{FilterMetadata: map[string]*structpb.Struct{
			accesslog.RateLimitMetadataNamespace: {Fields: map[string]*structpb.Value{
				"rule": structpb.NewStringValue("burst-rps"),
			}},
		}}
		log.Response.ResponseCodeDetails = "request_rate_limited"
	}

	if err := stream.SendMsg(&envoyalsv3.StreamAccessLogsMessage{
		Identifier: &envoyalsv3.StreamAccessLogsMessage_Identifier{LogName: accesslog.PublicLogName},
		LogEntries: &envoyalsv3.StreamAccessLogsMessage_HttpLogs{
			HttpLogs: &envoyalsv3.StreamAccessLogsMessage_HTTPAccessLogEntries{LogEntry: []*envoylogv3.HTTPAccessLogEntry{log}},
		},
	}); err != nil {
		t.Fatal(err)
	}

	if err := stream.CloseSend(); err != nil {
		t.Fatal(err)
	}

	if err := stream.RecvMsg(new(envoyalsv3.StreamAccessLogsResponse)); !errors.Is(err, io.EOF) {
		t.Fatalf("close Envoy ALS stream = %v, want EOF", err)
	}
}
