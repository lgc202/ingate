package aiproxy

import (
	"context"
	"log/slog"
	"testing"
	"testing/synctest"
	"time"

	"google.golang.org/grpc"

	alsv1 "github.com/lgc202/ingate/internal/pkg/rpc/gen/als/v1"
)

type modelLogReceiver struct {
	reported chan *alsv1.ModelLog
	delay    time.Duration
}

type mcpLogReceiver struct {
	reported chan *alsv1.MCPLog
}

func TestReporterFlushesQueuedLogsOnClose(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		reportedModel := make(chan *alsv1.ModelLog, 1)
		reportedMCP := make(chan *alsv1.MCPLog, 1)
		reporter := startAccessLogReporter(
			t.Context(),
			nil,
			modelLogReceiver{reported: reportedModel},
			mcpLogReceiver{reported: reportedMCP},
			slog.New(slog.DiscardHandler),
		)

		finalModel := &alsv1.ModelLog{Interrupted: true}
		finalMCP := &alsv1.MCPLog{McpMethod: "tools/call", McpName: "search"}
		reporter.EnqueueModel(finalModel)
		reporter.EnqueueMCP(finalMCP)

		if err := reporter.Close(); err != nil {
			t.Fatalf("Close() = %v", err)
		}

		// 关闭后重复 Close 与继续入队均安全无副作用。
		reporter.EnqueueModel(&alsv1.ModelLog{})
		if err := reporter.Close(); err != nil {
			t.Fatalf("second Close() = %v", err)
		}

		select {
		case got := <-reportedModel:
			if got != finalModel {
				t.Errorf("flushed model log = %v, want %v", got, finalModel)
			}
		default:
			t.Error("Close() did not flush queued model log")
		}

		select {
		case got := <-reportedMCP:
			if got != finalMCP {
				t.Errorf("flushed MCP log = %v, want %v", got, finalMCP)
			}
		default:
			t.Error("Close() did not flush queued MCP log")
		}

		if len(reporter.queue) != 0 {
			t.Errorf("closed reporter accepted enqueued log: len(queue) = %d", len(reporter.queue))
		}
	})
}

func TestReporterCloseCancelsStalledFlushAfterTimeout(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		reported := make(chan *alsv1.ModelLog, 1)
		reporter := startAccessLogReporter(
			t.Context(),
			nil,
			modelLogReceiver{reported: reported, delay: 2 * reportTimeout},
			mcpLogReceiver{},
			slog.New(slog.DiscardHandler),
		)

		reporter.EnqueueModel(&alsv1.ModelLog{Interrupted: true})
		if err := reporter.Close(); err != nil {
			t.Fatalf("Close(stalled ALS) = %v", err)
		}

		select {
		case got := <-reported:
			t.Errorf("stalled ALS flush unexpectedly succeeded with %v", got)
		default:
		}
	})
}

func TestReporterFlushesBufferedLogsOnTimer(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		reportedModel := make(chan *alsv1.ModelLog, 1)
		reporter := startAccessLogReporter(
			t.Context(),
			nil,
			modelLogReceiver{reported: reportedModel},
			mcpLogReceiver{},
			slog.New(slog.DiscardHandler),
		)
		defer func() {
			if err := reporter.Close(); err != nil {
				t.Errorf("Close() = %v", err)
			}
		}()

		want := &alsv1.ModelLog{RequestedModel: "gpt-4o"}
		reporter.EnqueueModel(want)

		time.Sleep(flushInterval)
		synctest.Wait()

		select {
		case got := <-reportedModel:
			if got != want {
				t.Fatalf("timer-flushed log = %v, want %v", got, want)
			}
		default:
			t.Fatal("on-demand flush timer did not flush queued log")
		}
	})
}

func (r modelLogReceiver) ReportModelLogs(
	ctx context.Context,
	request *alsv1.ReportModelLogsRequest,
	_ ...grpc.CallOption,
) (*alsv1.ReportModelLogsResponse, error) {
	if r.delay > 0 {
		timer := time.NewTimer(r.delay)
		defer timer.Stop()
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-timer.C:
		}
	}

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
