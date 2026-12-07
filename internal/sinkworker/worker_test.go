package sinkworker

import (
	"testing"
	"time"

	"github.com/twmb/franz-go/pkg/kgo"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	alsv1 "github.com/lgc202/ingate/api/als/v1"
	"github.com/lgc202/ingate/internal/pkg/accesslog"
)

func TestRejectedEventsKeepSourceCoordinates(t *testing.T) {
	record := &kgo.Record{
		Topic: accesslog.Topic, Partition: 1, Offset: 2,
		Key: make([]byte, accesslog.MaxEventBytes+1), Value: []byte{0xff},
	}

	events, rejected, err := partitionEvents([]*kgo.Record{record}, time.Now())
	if err != nil || len(events) != 0 || len(rejected) != 1 {
		t.Fatalf("partitionEvents returned %d accepted, %d rejected, error %v", len(events), len(rejected), err)
	}

	deadLetter := rejected[0]
	if deadLetter.Topic != accesslog.DeadLetterTopic || len(deadLetter.Key) != 0 {
		t.Fatalf("dead letter topic = %q, key length = %d", deadLetter.Topic, len(deadLetter.Key))
	}

	event := new(alsv1.RejectedAccessEvent)
	if err := proto.Unmarshal(deadLetter.Value, event); err != nil {
		t.Fatal(err)
	}

	if event.GetTopic() != record.Topic || event.GetPartition() != record.Partition ||
		event.GetOffset() != record.Offset || event.GetReason() != "invalid_protobuf" {
		t.Errorf("dead letter contains incorrect source coordinates or reason: %v", event)
	}
}

func TestPartitionEventsBoundsFutureClockSkew(t *testing.T) {
	const requestID = "550e8400-e29b-41d4-a716-446655440000"
	now := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	for _, tt := range []struct {
		name   string
		start  time.Time
		reason string
	}{
		{name: "allowed clock skew", start: now.Add(maxClockSkew)},
		{name: "future request", start: now.Add(maxClockSkew + time.Millisecond), reason: "future_start_time"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			event := &alsv1.AccessEvent{
				Namespace: "test", RequestId: requestID, StartTime: timestamppb.New(tt.start),
				Payload: &alsv1.AccessEvent_AccessLog{AccessLog: &alsv1.HTTPAccessLog{StatusCode: 200}},
			}
			data, err := proto.Marshal(event)
			if err != nil {
				t.Fatal(err)
			}

			record := &kgo.Record{Key: []byte(accesslog.PartitionKey(event.GetNamespace(), requestID)), Value: data}
			fresh, deadLetters, err := partitionEvents([]*kgo.Record{record}, now)
			if err != nil {
				t.Fatal(err)
			}

			if tt.reason == "" {
				if len(fresh) != 1 || len(deadLetters) != 0 {
					t.Errorf("partitionEvents accepted %d and rejected %d events, want one accepted", len(fresh), len(deadLetters))
				}

				return
			}

			if len(fresh) != 0 || len(deadLetters) != 1 {
				t.Fatalf("partitionEvents accepted %d and rejected %d events, want one rejection", len(fresh), len(deadLetters))
			}

			rejection := new(alsv1.RejectedAccessEvent)
			if err := proto.Unmarshal(deadLetters[0].Value, rejection); err != nil || rejection.GetReason() != tt.reason {
				t.Errorf("dead letter reason = %q, error = %v, want %q", rejection.GetReason(), err, tt.reason)
			}
		})
	}
}

func TestPartitionEventsDeduplicatesMCPLogsByEventType(t *testing.T) {
	const requestID = "550e8400-e29b-41d4-a716-446655440000"
	now := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	key := []byte(accesslog.PartitionKey("team-a", requestID))
	marshal := func(event *alsv1.AccessEvent) *kgo.Record {
		t.Helper()
		data, err := proto.Marshal(event)
		if err != nil {
			t.Fatal(err)
		}

		return &kgo.Record{Key: key, Value: data}
	}

	access := marshal(&alsv1.AccessEvent{
		Namespace: "team-a", RequestId: requestID, StartTime: timestamppb.New(now),
		Payload: &alsv1.AccessEvent_AccessLog{AccessLog: &alsv1.HTTPAccessLog{StatusCode: 200}},
	})
	mcp := marshal(&alsv1.AccessEvent{
		Namespace: "team-a", RequestId: requestID, StartTime: timestamppb.New(now),
		Payload: &alsv1.AccessEvent_McpLog{McpLog: &alsv1.MCPAccessLog{McpMethod: "tools/call", McpName: "search"}},
	})

	events, rejected, err := partitionEvents([]*kgo.Record{access, mcp, mcp}, now)
	if err != nil || len(rejected) != 0 || len(events) != 2 {
		t.Fatalf("partitionEvents = (%d events, %d rejected, %v), want 2 distinct events", len(events), len(rejected), err)
	}

	if events[0].key != "ingate:access-log:v1:team-a/"+requestID+"/access_log" ||
		events[1].key != "ingate:access-log:v1:team-a/"+requestID+"/mcp_log" {
		t.Errorf("dedup keys = (%q, %q), want access_log and mcp_log", events[0].key, events[1].key)
	}
}
