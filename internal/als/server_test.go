package als

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"testing"

	envoytypev3 "github.com/envoyproxy/go-control-plane/envoy/config/core/v3"
	envoylogv3 "github.com/envoyproxy/go-control-plane/envoy/data/accesslog/v3"
	envoyalsv3 "github.com/envoyproxy/go-control-plane/envoy/service/accesslog/v3"
	"github.com/twmb/franz-go/pkg/kgo"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	alsv1 "github.com/lgc202/ingate/api/als/v1"
	"github.com/lgc202/ingate/internal/pkg/accesslog"
)

func TestReceiveAccessLogs(t *testing.T) {
	batches := make(chan []*kgo.Record, 2)
	server := newServer(func(records []*kgo.Record) bool {
		batches <- records
		return true
	}, slog.New(slog.NewTextHandler(io.Discard, nil)))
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

	access, key := receivedEvent(t, batches)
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

	model, modelKey := receivedEvent(t, batches)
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

	mcpEvent, mcpKey := receivedEvent(t, batches)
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

func receivedEvent(t *testing.T, batches <-chan []*kgo.Record) (*alsv1.AccessEvent, string) {
	t.Helper()

	select {
	case records := <-batches:
		if len(records) != 1 {
			t.Fatalf("received batch length = %d, want 1", len(records))
		}

		event := new(alsv1.AccessEvent)
		if err := proto.Unmarshal(records[0].Value, event); err != nil {
			t.Fatal(err)
		}

		return event, string(records[0].Key)
	default:
		t.Fatal("RPC completed before queuing the event")
		return nil, ""
	}
}
