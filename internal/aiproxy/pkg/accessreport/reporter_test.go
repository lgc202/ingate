package accessreport

import (
	"context"
	"log/slog"
	"testing"
	"testing/synctest"

	"google.golang.org/grpc"

	alsv1 "github.com/lgc202/ingate/api/als/v1"
)

type modelLogReceiver struct {
	reported chan *alsv1.ModelLog
}

type mcpLogReceiver struct {
	reported chan *alsv1.MCPLog
}

func (r modelLogReceiver) ReportModelLogs(
	_ context.Context,
	request *alsv1.ReportModelLogsRequest,
	_ ...grpc.CallOption,
) (*alsv1.ReportModelLogsResponse, error) {
	for _, log := range request.GetLogs() {
		r.reported <- log
	}

	return &alsv1.ReportModelLogsResponse{}, nil
}

func (r mcpLogReceiver) ReportMCPLogs(
	_ context.Context,
	request *alsv1.ReportMCPLogsRequest,
	_ ...grpc.CallOption,
) (*alsv1.ReportMCPLogsResponse, error) {
	for _, log := range request.GetLogs() {
		r.reported <- log
	}

	return &alsv1.ReportMCPLogsResponse{}, nil
}

func TestReporterFlushesFinalLogFromActiveHandler(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		reporter, err := New("/unused.sock", slog.Default())
		if err != nil {
			t.Fatal(err)
		}

		reported := make(chan *alsv1.ModelLog, 1)
		reportedMCP := make(chan *alsv1.MCPLog, 1)
		reporter.client = modelLogReceiver{reported: reported}
		reporter.mcpClient = mcpLogReceiver{reported: reportedMCP}
		reporter.Start(t.Context())
		if !reporter.Begin() {
			t.Fatal("reporter did not accept active handler")
		}

		closed := make(chan error, 1)
		go func() { closed <- reporter.Close() }()
		synctest.Wait()

		select {
		case <-closed:
			t.Fatal("reporter closed while an active handler had a final log to send")
		default:
		}

		if reporter.Begin() {
			reporter.End()
			t.Error("reporter accepted a new handler during shutdown")
		}

		final := &alsv1.ModelLog{Interrupted: true}
		finalMCP := &alsv1.MCPLog{McpMethod: "tools/call", McpName: "search"}
		reporter.Enqueue(final)
		reporter.EnqueueMCP(finalMCP)
		reporter.End()
		if err := <-closed; err != nil {
			t.Fatal(err)
		}

		select {
		case got := <-reported:
			if got != final {
				t.Errorf("reporter flushed %v, want %v", got, final)
			}
		default:
			t.Error("shutdown did not flush the handler's final log")
		}

		select {
		case got := <-reportedMCP:
			if got != finalMCP {
				t.Errorf("reporter flushed MCP log %v, want %v", got, finalMCP)
			}
		default:
			t.Error("shutdown did not flush the handler's final MCP log")
		}
	})
}
