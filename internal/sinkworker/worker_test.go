package sinkworker

import (
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/twmb/franz-go/pkg/kerr"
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

	events, rejected, err := decodePartition([]*kgo.Record{record}, time.Now())
	if err != nil || len(events) != 0 || len(rejected) != 1 {
		t.Fatalf("decodePartition returned %d accepted, %d rejected, error %v", len(events), len(rejected), err)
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

func TestDecodePartitionBoundsFutureClockSkew(t *testing.T) {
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
			fresh, deadLetters, err := decodePartition([]*kgo.Record{record}, now)
			if err != nil {
				t.Fatal(err)
			}

			if tt.reason == "" {
				if len(fresh) != 1 || len(deadLetters) != 0 {
					t.Errorf("decodePartition accepted %d and rejected %d events, want one accepted", len(fresh), len(deadLetters))
				}

				return
			}

			if len(fresh) != 0 || len(deadLetters) != 1 {
				t.Fatalf("decodePartition accepted %d and rejected %d events, want one rejection", len(fresh), len(deadLetters))
			}

			rejection := new(alsv1.RejectedAccessEvent)
			if err := proto.Unmarshal(deadLetters[0].Value, rejection); err != nil || rejection.GetReason() != tt.reason {
				t.Errorf("dead letter reason = %q, error = %v, want %q", rejection.GetReason(), err, tt.reason)
			}
		})
	}
}

func TestDecodePartitionDeduplicatesMCPLogsByEventType(t *testing.T) {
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

	events, rejected, err := decodePartition([]*kgo.Record{access, mcp, mcp}, now)
	if err != nil || len(rejected) != 0 || len(events) != 2 {
		t.Fatalf("decodePartition = (%d events, %d rejected, %v), want 2 distinct events", len(events), len(rejected), err)
	}

	if dedupKey(events[0].id) != "ingate:access-log:v1:team-a/"+requestID+"/access_log" ||
		dedupKey(events[1].id) != "ingate:access-log:v1:team-a/"+requestID+"/mcp_log" {
		t.Errorf("dedup keys = (%q, %q), want access_log and mcp_log", dedupKey(events[0].id), dedupKey(events[1].id))
	}
}

func TestDedupStoreRefreshesWindowOnHit(t *testing.T) {
	server := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: server.Addr()})
	t.Cleanup(func() {
		if err := client.Close(); err != nil {
			t.Error(err)
		}
	})

	const eventID = "team-a/req-1/access_log"
	const ttl = 15 * time.Minute
	store := &dedupStore{redis: client, ttl: ttl}
	input := []decodedEvent{{id: eventID}}
	if err := store.markWritten(t.Context(), input); err != nil {
		t.Fatal(err)
	}

	server.FastForward(10 * time.Minute)
	fresh, err := store.unseen(t.Context(), input)
	if err != nil || len(fresh) != 0 || server.TTL(dedupKey(eventID)) != ttl {
		t.Fatalf("dedup hit = (%d fresh, %v, TTL %s), want refreshed 15m", len(fresh), err, server.TTL(dedupKey(eventID)))
	}

	server.FastForward(ttl)
	fresh, err = store.unseen(t.Context(), input)
	if err != nil || len(fresh) != 1 {
		t.Errorf("expired marker = (%d fresh, %v), want one fresh event", len(fresh), err)
	}
}

func TestCollectProduceFailuresKeepsOnlyUnconfirmed(t *testing.T) {
	first := &kgo.Record{Offset: 9}
	second := &kgo.Record{Offset: 10}
	transient := errors.New("temporarily unavailable")

	failed, confirmed, err := collectProduceFailures(kgo.ProduceResults{
		{Record: first},
		{Record: second, Err: transient},
	})
	if confirmed != 1 || !errors.Is(err, transient) || !slices.Equal(failed, []*kgo.Record{second}) {
		t.Fatalf("collectProduceFailures(partial) = (%v, %d, %v), want ([offset 10], 1, transient)", failed, confirmed, err)
	}

	failed, confirmed, err = collectProduceFailures(kgo.ProduceResults{{Record: second}})
	if confirmed != 1 || err != nil || len(failed) != 0 {
		t.Errorf("collectProduceFailures(all ok) = (%v, %d, %v), want ([], 1, nil)", failed, confirmed, err)
	}
}

func TestGroupByPartitionMergesRecordsAndSkipsEmpty(t *testing.T) {
	r1 := &kgo.Record{Partition: 1, Offset: 1}
	r2 := &kgo.Record{Partition: 1, Offset: 2}
	r3 := &kgo.Record{Partition: 2, Offset: 5}
	fetches := kgo.Fetches{
		{Topics: []kgo.FetchTopic{{
			Topic: accesslog.Topic,
			Partitions: []kgo.FetchPartition{
				{Partition: 0},
				{Partition: 1, Records: []*kgo.Record{r1}},
				{Partition: 2, Records: []*kgo.Record{r3}},
			},
		}}},
		{Topics: []kgo.FetchTopic{{
			Topic:      accesslog.Topic,
			Partitions: []kgo.FetchPartition{{Partition: 1, Records: []*kgo.Record{r2}}},
		}}},
	}

	groups := groupByPartition(fetches)
	if len(groups) != 2 {
		t.Fatalf("groupByPartition returned %d groups, want 2", len(groups))
	}

	byPartition := make(map[int32][]*kgo.Record, len(groups))
	for _, records := range groups {
		byPartition[records[0].Partition] = records
	}

	if !slices.Equal(byPartition[1], []*kgo.Record{r1, r2}) || !slices.Equal(byPartition[2], []*kgo.Record{r3}) {
		t.Errorf("grouped records = %v, want partition 1=[1,2] and partition 2=[5]", byPartition)
	}
}

func TestKafkaErrorClassification(t *testing.T) {
	if !groupOwnershipLost(kerr.RebalanceInProgress) || groupOwnershipLost(kerr.RequestTimedOut) {
		t.Error("groupOwnershipLost misclassified Kafka error")
	}

	if !fatalFetch(kerr.TopicAuthorizationFailed) || !fatalFetch(&kgo.ErrDataLoss{}) || fatalFetch(kerr.RequestTimedOut) {
		t.Error("fatalFetch misclassified Kafka error")
	}
}
