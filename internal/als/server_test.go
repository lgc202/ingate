package als

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"strings"
	"testing"
	"time"

	envoytypev3 "github.com/envoyproxy/go-control-plane/envoy/config/core/v3"
	envoylogv3 "github.com/envoyproxy/go-control-plane/envoy/data/accesslog/v3"
	envoyalsv3 "github.com/envoyproxy/go-control-plane/envoy/service/accesslog/v3"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/structpb"
	"google.golang.org/protobuf/types/known/timestamppb"
	"google.golang.org/protobuf/types/known/wrapperspb"

	"github.com/lgc202/ingate/internal/pkg/accesslog"
	alsv1 "github.com/lgc202/ingate/internal/pkg/rpc/gen/als/v1"
	pkgserver "github.com/lgc202/ingate/internal/pkg/server"
)

type panicALSServer struct {
	envoyalsv3.UnimplementedAccessLogServiceServer
	alsv1.UnimplementedModelLogServiceServer
	alsv1.UnimplementedMCPLogServiceServer
	panicValue string
}

func (s *panicALSServer) StreamAccessLogs(envoyalsv3.AccessLogService_StreamAccessLogsServer) error {
	panic(s.panicValue)
}

func (s *panicALSServer) ReportModelLogs(context.Context, *alsv1.ReportModelLogsRequest) (*alsv1.ReportModelLogsResponse, error) {
	panic(s.panicValue)
}

func (s *panicALSServer) ReportMCPLogs(context.Context, *alsv1.ReportMCPLogsRequest) (*alsv1.ReportMCPLogsResponse, error) {
	panic(s.panicValue)
}

type blockingModelServer struct {
	alsv1.UnimplementedModelLogServiceServer
	entered chan struct{}
	release chan struct{}
}

func (s *blockingModelServer) ReportModelLogs(context.Context, *alsv1.ReportModelLogsRequest) (*alsv1.ReportModelLogsResponse, error) {
	close(s.entered)
	<-s.release

	return &alsv1.ReportModelLogsResponse{}, nil
}

func TestReceiveAccessLogs(t *testing.T) {
	buf := newMemoryBuffer(maxMemoryRecords, maxMemoryBytes)
	srv := newServer(buf, slog.New(slog.NewTextHandler(io.Discard, nil)))
	connection := dialALS(t, srv.Server())
	const id = "7ca97027-e152-4e6c-8522-154bb4ad3467"
	start := timestamppb.Now()

	// Envoy 的原生客户端允许服务端不发送响应消息。
	stream, err := connection.NewStream(t.Context(), &grpc.StreamDesc{
		ClientStreams: true, ServerStreams: true,
	}, envoyalsv3.AccessLogService_StreamAccessLogs_FullMethodName)
	if err != nil {
		t.Fatal(err)
	}

	err = stream.SendMsg(&envoyalsv3.StreamAccessLogsMessage{
		Identifier: &envoyalsv3.StreamAccessLogsMessage_Identifier{LogName: accesslog.PublicLogName},
		LogEntries: &envoyalsv3.StreamAccessLogsMessage_HttpLogs{
			HttpLogs: &envoyalsv3.StreamAccessLogsMessage_HTTPAccessLogEntries{
				LogEntry: []*envoylogv3.HTTPAccessLogEntry{{
					CommonProperties: &envoylogv3.AccessLogCommon{
						StartTime: start, RouteName: "ai/ingress/gateway/team-a/public/listener/api/v1/responses",
					},
					Request: &envoylogv3.HTTPRequestProperties{
						RequestId: id, RequestMethod: envoytypev3.RequestMethod_POST, Path: "/v1/responses?key=private",
					},
				}},
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	if err := stream.CloseSend(); err != nil {
		t.Fatal(err)
	}

	if err := stream.RecvMsg(new(envoyalsv3.StreamAccessLogsResponse)); !errors.Is(err, io.EOF) {
		t.Fatalf("close Envoy stream = %v, want EOF without response message", err)
	}

	access, key := receivedEvent(t, buf)
	if access.GetRequestId() != id || access.GetAccessLog().GetPath() != "/v1/responses" || access.GetNamespace() != "team-a" {
		t.Errorf("unexpected public access event: %v", access)
	}

	reporter := alsv1.NewModelLogServiceClient(connection)
	_, err = reporter.ReportModelLogs(t.Context(), &alsv1.ReportModelLogsRequest{Logs: []*alsv1.ModelLog{
		{RequestId: id, Namespace: "team-a", StartTime: start, InputTokens: new(uint64(0))},
	}})
	if err != nil {
		t.Fatal(err)
	}

	model, modelKey := receivedEvent(t, buf)
	if model.GetRequestId() != id || model.GetModelLog().InputTokens == nil || model.GetModelLog().OutputTokens != nil {
		t.Errorf("unexpected model access event: %v", model)
	}

	if key != modelKey || !proto.Equal(access.GetStartTime(), model.GetStartTime()) {
		t.Errorf("model key or start time differs from public access event: %q, %v", modelKey, model.GetStartTime())
	}

	_, err = reporter.ReportModelLogs(t.Context(), &alsv1.ReportModelLogsRequest{Logs: []*alsv1.ModelLog{
		{RequestId: "client-supplied-invalid", Namespace: "team-a"},
	}})
	if status.Code(err) != codes.InvalidArgument {
		t.Errorf("invalid model record error = %v, want InvalidArgument", err)
	}

	mcpReporter := alsv1.NewMCPLogServiceClient(connection)
	_, err = mcpReporter.ReportMCPLogs(t.Context(), &alsv1.ReportMCPLogsRequest{Logs: []*alsv1.MCPLog{
		{
			RequestId: id, Namespace: "team-a", StartTime: start,
			RouteName: "team-a/tools", ConsumerName: "client-a", BackendName: "team-a/tools-network",
			McpMethod: "tools/call", McpName: "get_weather", Reason: "MCP_FORBIDDEN", StatusCode: 403,
		},
	}})
	if err != nil {
		t.Fatal(err)
	}

	mcpEvent, mcpKey := receivedEvent(t, buf)
	if mcpEvent.GetRequestId() != id || mcpEvent.GetMcpLog().GetMcpMethod() != "tools/call" ||
		mcpEvent.GetMcpLog().GetMcpName() != "get_weather" || mcpEvent.GetMcpLog().GetConsumerName() != "client-a" ||
		mcpEvent.GetMcpLog().GetStatusCode() != 403 {
		t.Errorf("unexpected MCP access event: %v", mcpEvent)
	}

	if key != mcpKey || !proto.Equal(access.GetStartTime(), mcpEvent.GetStartTime()) {
		t.Errorf("MCP key or start time differs from public access event: %q, %v", mcpKey, mcpEvent.GetStartTime())
	}

	_, err = mcpReporter.ReportMCPLogs(t.Context(), &alsv1.ReportMCPLogsRequest{Logs: []*alsv1.MCPLog{
		{RequestId: "client-supplied-invalid", Namespace: "team-a"},
	}})
	if status.Code(err) != codes.InvalidArgument {
		t.Errorf("invalid MCP record error = %v, want InvalidArgument", err)
	}
}

func TestReportLogsReturnsUnavailableWhenBufferFull(t *testing.T) {
	buf := newMemoryBuffer(1, maxMemoryBytes)
	srv := newServer(buf, slog.New(slog.DiscardHandler))
	connection := dialALS(t, srv.Server())
	const id = "7ca97027-e152-4e6c-8522-154bb4ad3467"
	start := timestamppb.Now()

	reporter := alsv1.NewModelLogServiceClient(connection)
	req := &alsv1.ReportModelLogsRequest{Logs: []*alsv1.ModelLog{
		{RequestId: id, Namespace: "team-a", StartTime: start},
	}}
	if _, err := reporter.ReportModelLogs(t.Context(), req); err != nil {
		t.Fatal(err)
	}

	if _, err := reporter.ReportModelLogs(t.Context(), req); status.Code(err) != codes.Unavailable {
		t.Errorf("full buffer error = %v, want Unavailable", err)
	}
}

func TestReceiveHTTPRateLimitAttribution(t *testing.T) {
	for _, tt := range []struct {
		name     string
		status   uint32
		detail   string
		rule     string
		wantRule string
	}{
		{name: "gateway limit", status: 429, detail: "request_rate_limited", rule: "burst-rps", wantRule: "burst-rps"},
		{name: "gateway limit without metadata", status: 429, detail: "request_rate_limited"},
		{name: "bounded rule", status: 429, detail: "request_rate_limited", rule: strings.Repeat("界", 160), wantRule: strings.Repeat("界", 128)},
		{name: "fail closed", status: 503, detail: "rate_limiter_error", rule: "ignored"},
		{name: "upstream limit", status: 429, detail: "via_upstream", rule: "ignored"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			buf := newMemoryBuffer(maxMemoryRecords, maxMemoryBytes)
			r := receiver{buffer: buf, logger: slog.New(slog.NewTextHandler(io.Discard, nil))}
			log := &envoylogv3.HTTPAccessLogEntry{
				CommonProperties: &envoylogv3.AccessLogCommon{
					StartTime: timestamppb.Now(), RouteName: "team-a/orders/rule/0/match/0",
				},
				Request: &envoylogv3.HTTPRequestProperties{
					RequestId: "7ca97027-e152-4e6c-8522-154bb4ad3467", RequestMethod: envoytypev3.RequestMethod_GET, Path: "/orders",
				},
				Response: &envoylogv3.HTTPResponseProperties{
					ResponseCode: wrapperspb.UInt32(tt.status), ResponseCodeDetails: tt.detail,
				},
			}
			if tt.rule != "" {
				log.CommonProperties.Metadata = &envoytypev3.Metadata{FilterMetadata: map[string]*structpb.Struct{
					"ingate.ratelimit": {Fields: map[string]*structpb.Value{
						"decision": structpb.NewStringValue("over_limit"),
						"rule":     structpb.NewStringValue(tt.rule),
						"route":    structpb.NewStringValue("team-a/orders"),
					}},
				}}
			}

			r.receiveHTTP(&envoyalsv3.StreamAccessLogsMessage{LogEntries: &envoyalsv3.StreamAccessLogsMessage_HttpLogs{
				HttpLogs: &envoyalsv3.StreamAccessLogsMessage_HTTPAccessLogEntries{LogEntry: []*envoylogv3.HTTPAccessLogEntry{log}},
			}})

			event, _ := receivedEvent(t, buf)
			got := event.GetAccessLog()
			if got.GetStatusCode() != tt.status || got.GetResponseDetail() != tt.detail || got.GetRateLimitRule() != tt.wantRule {
				t.Errorf("receiveHTTP(%d, %q) = (%d, %q, %q), want (%d, %q, %q)", tt.status, tt.detail,
					got.GetStatusCode(), got.GetResponseDetail(), got.GetRateLimitRule(), tt.status, tt.detail, tt.wantRule)
			}
		})
	}
}

func TestALSPanicRecovery(t *testing.T) {
	const id = "7ca97027-e152-4e6c-8522-154bb4ad3467"
	start := timestamppb.Now()
	const panicValue = "test ALS panic"
	var logs bytes.Buffer

	server := grpc.NewServer(serverOptions(slog.New(slog.NewJSONHandler(&logs, nil)))...)
	handler := &panicALSServer{panicValue: panicValue}
	envoyalsv3.RegisterAccessLogServiceServer(server, handler)
	alsv1.RegisterModelLogServiceServer(server, handler)
	alsv1.RegisterMCPLogServiceServer(server, handler)
	connection := dialALS(t, server)

	model := alsv1.NewModelLogServiceClient(connection)
	_, err := model.ReportModelLogs(t.Context(), &alsv1.ReportModelLogsRequest{
		Logs: []*alsv1.ModelLog{{RequestId: id, Namespace: "team-a", StartTime: start}},
	})
	assertRecoveredPanic(t, err)

	mcp := alsv1.NewMCPLogServiceClient(connection)
	_, err = mcp.ReportMCPLogs(t.Context(), &alsv1.ReportMCPLogsRequest{
		Logs: []*alsv1.MCPLog{{RequestId: id, Namespace: "team-a", StartTime: start}},
	})
	assertRecoveredPanic(t, err)

	stream, err := envoyalsv3.NewAccessLogServiceClient(connection).StreamAccessLogs(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	_, err = stream.CloseAndRecv()
	assertRecoveredPanic(t, err)

	server.Stop()
	if output := logs.String(); strings.Count(output, `"panic":"`+panicValue+`"`) != 3 ||
		strings.Count(output, `"stack":"goroutine`) != 3 {
		t.Errorf("panic logs = %q, want a panic value and stack for each RPC", output)
	}
}

func TestALSGracefulStopDeadline(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	defer close(release)

	const timeout = 25 * time.Millisecond
	listener := bufconn.Listen(128 * 1024)
	srv := pkgserver.NewGRPCServer(pkgserver.GRPCConfig{
		Name:            "ALS test gRPC server",
		ShutdownTimeout: timeout,
		Logger:          slog.New(slog.DiscardHandler),
	}, func(registrar grpc.ServiceRegistrar) {
		alsv1.RegisterModelLogServiceServer(registrar, &blockingModelServer{entered: entered, release: release})
	})

	serveCtx, stopServe := context.WithCancel(t.Context())
	defer stopServe()

	serveDone := make(chan error, 1)
	go func() {
		serveDone <- srv.Serve(serveCtx, listener)
	}()

	connection, err := grpc.NewClient("passthrough:///test-als-deadline",
		grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) {
			return listener.DialContext(ctx)
		}),
	)
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() {
		if err := connection.Close(); err != nil {
			t.Error(err)
		}
	})

	model := alsv1.NewModelLogServiceClient(connection)
	rpcDone := make(chan error, 1)
	go func() {
		_, err := model.ReportModelLogs(t.Context(), &alsv1.ReportModelLogsRequest{
			Logs: []*alsv1.ModelLog{{
				RequestId: "7ca97027-e152-4e6c-8522-154bb4ad3467", Namespace: "team-a", StartTime: timestamppb.Now(),
			}},
		})
		rpcDone <- err
	}()

	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("RPC did not reach the handler")
	}

	stopServe()

	select {
	case err := <-serveDone:
		if err != nil {
			t.Errorf("Serve() forced stop error = %v, want nil", err)
		}
	case <-time.After(time.Second):
		t.Fatal("forced stop blocked on the handler")
	}

	select {
	case err := <-rpcDone:
		if status.Code(err) != codes.Unavailable {
			t.Errorf("RPC after forced stop = %v, want Unavailable", err)
		}
	case <-time.After(time.Second):
		t.Fatal("forced stop did not close the connection")
	}
}

func receivedEvent(t *testing.T, buf *memoryBuffer) (*alsv1.AccessEvent, string) {
	t.Helper()

	records := buf.take(10)
	if len(records) != 1 {
		t.Fatalf("received batch length = %d, want 1", len(records))
	}

	event := new(alsv1.AccessEvent)
	if err := proto.Unmarshal(records[0].Value, event); err != nil {
		t.Fatal(err)
	}

	return event, string(records[0].Key)
}

func assertRecoveredPanic(t *testing.T, err error) {
	t.Helper()

	if status.Code(err) != codes.Internal || status.Convert(err).Message() != "access log service internal error" {
		t.Errorf("recovered panic = %v, want generic Internal status", err)
	}
}

func dialALS(t *testing.T, server *grpc.Server) *grpc.ClientConn {
	t.Helper()

	listener := bufconn.Listen(128 * 1024)
	t.Cleanup(server.Stop)
	go func() {
		if err := server.Serve(listener); err != nil && !errors.Is(err, grpc.ErrServerStopped) {
			t.Error(err)
		}
	}()

	connection, err := grpc.NewClient("passthrough:///test-als",
		grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) {
			return listener.DialContext(ctx)
		}),
	)
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() {
		if err := connection.Close(); err != nil {
			t.Error(err)
		}
	})

	return connection
}
