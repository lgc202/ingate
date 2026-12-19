package clickhouse

import (
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"google.golang.org/protobuf/types/known/timestamppb"

	alsv1 "github.com/lgc202/ingate/internal/pkg/rpc/gen/als/v1"
)

func TestEventRowFromProto(t *testing.T) {
	started := time.Date(2026, 12, 14, 10, 0, 0, 123_000_000, time.UTC)
	inputTokens := uint64(42)
	outputTokens := uint64(18)

	row := eventRowFromProto(&alsv1.AccessEvent{
		Namespace: "team-a",
		RequestId: "11111111-1111-1111-1111-111111111111",
		StartTime: timestamppb.New(started),
		Payload: &alsv1.AccessEvent_ModelLog{
			ModelLog: &alsv1.ModelAccessLog{
				RouteName:      "models",
				ConsumerName:   "client-a",
				BackendName:    "deepseek",
				RequestedModel: "coding",
				UpstreamModel:  "deepseek-reasoner",
				InputTokens:    &inputTokens,
				OutputTokens:   &outputTokens,
				Fallback:       true,
				AttemptCount:   2,
			},
		},
	})

	want := eventRow{
		Namespace:      "team-a",
		RequestID:      "11111111-1111-1111-1111-111111111111",
		StartTime:      started,
		EventType:      "model_log",
		RouteName:      "models",
		ConsumerName:   "client-a",
		BackendName:    "deepseek",
		RequestedModel: "coding",
		UpstreamModel:  "deepseek-reasoner",
		InputTokens:    &inputTokens,
		OutputTokens:   &outputTokens,
		Fallback:       true,
		AttemptCount:   2,
	}
	if diff := cmp.Diff(want, row); diff != "" {
		t.Errorf("eventRowFromProto(model_log) mismatch (-want +got):\n%s", diff)
	}
}
