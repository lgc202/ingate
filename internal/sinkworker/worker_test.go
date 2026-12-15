package sinkworker

import (
	"context"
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

	"github.com/lgc202/ingate/internal/pkg/accesslog"
	alsv1 "github.com/lgc202/ingate/internal/pkg/rpc/gen/als/v1"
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

func TestPartitionQueueBatchingAndBackpressure(t *testing.T) {
	const (
		batchSize = 3
		highWater = 5
		lowWater  = 2
	)

	q := newPartitionQueue()
	r := func(offset int64) *kgo.Record {
		return &kgo.Record{Topic: accesslog.Topic, Partition: 1, Offset: offset}
	}

	// 低于批阈值时非强制出队只标记 hasPending，等待定时刷写。
	if q.enqueue([]*kgo.Record{r(1), r(2)}, highWater) {
		t.Fatal("enqueue below high water unexpectedly triggered pause")
	}

	res := q.dequeue(batchSize, lowWater, false)
	if len(res.records) != 0 || !res.hasPending || res.shouldResume || res.done {
		t.Fatalf("dequeue below batch size = %+v, want pending without records", res)
	}

	// 达到高水位时触发一次暂停，后续继续入队不重复触发暂停。
	if !q.enqueue([]*kgo.Record{r(3), r(4), r(5)}, highWater) {
		t.Fatal("enqueue at high water did not trigger pause")
	}

	if q.enqueue([]*kgo.Record{r(6)}, highWater) {
		t.Fatal("second enqueue while already paused unexpectedly re-triggered pause")
	}

	// 首次出队取走 3 条，剩余 3 条仍高于低水位 2，不恢复拉取。
	first := q.dequeue(batchSize, lowWater, false)
	if len(first.records) != 3 || first.records[0].Offset != 1 || first.records[2].Offset != 3 ||
		first.shouldResume || !first.hasPending {
		t.Fatalf("first dequeue = %+v, want offsets 1..3 still paused", first)
	}

	// 第二次出队后队列清空（<= 低水位），恢复拉取。
	second := q.dequeue(batchSize, lowWater, false)
	if len(second.records) != 3 || second.records[0].Offset != 4 || second.records[2].Offset != 6 ||
		!second.shouldResume || second.hasPending {
		t.Fatalf("second dequeue = %+v, want offsets 4..6 with resume", second)
	}

	// 强制刷写（定时触发）应取出不足批大小的残留记录。
	if q.enqueue([]*kgo.Record{r(7)}, highWater) {
		t.Fatal("single record enqueue unexpectedly triggered pause")
	}

	timed := q.dequeue(batchSize, lowWater, true)
	if len(timed.records) != 1 || timed.records[0].Offset != 7 || timed.shouldResume || timed.hasPending {
		t.Fatalf("forced dequeue = %+v, want single offset 7", timed)
	}
}

func TestPartitionQueueDrainFlushesRemainingAndRejectsLateEnqueue(t *testing.T) {
	q := newPartitionQueue()
	r1 := &kgo.Record{Offset: 10}
	r2 := &kgo.Record{Offset: 11}
	r3 := &kgo.Record{Offset: 12}

	q.enqueue([]*kgo.Record{r1, r2}, 10)
	q.startDrain()

	if !q.isDraining() {
		t.Fatal("queue should report draining after startDrain")
	}

	if q.enqueue([]*kgo.Record{r3}, 10) {
		t.Fatal("enqueue during drain unexpectedly triggered pause")
	}

	// 排空模式下即使不足 batchSize 也必须全部吐出，且不包含排空后晚到的记录。
	res := q.dequeue(10, 2, false)
	if !slices.Equal(res.records, []*kgo.Record{r1, r2}) || res.done {
		t.Fatalf("drain dequeue = %+v, want offsets [10,11] before done", res)
	}

	// 队列排空完毕后返回 done=true。
	end := q.dequeue(10, 2, false)
	if len(end.records) != 0 || !end.done {
		t.Fatalf("final drain dequeue = %+v, want empty with done=true", end)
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

func TestPartitionQueueConcurrentOrderAndDrain(t *testing.T) {
	const total = 500
	q := newPartitionQueue()
	done := make(chan []int64, 1)

	go func() {
		offsets := make([]int64, 0, total)
		for {
			res := q.dequeue(16, 8, false)
			for _, rec := range res.records {
				offsets = append(offsets, rec.Offset)
			}

			if len(res.records) > 0 {
				continue
			}

			if res.done {
				done <- offsets
				return
			}

			<-q.notify
		}
	}()

	for i := range total {
		q.enqueue([]*kgo.Record{{Offset: int64(i)}}, 32)
	}

	q.startDrain()

	offsets := <-done
	if len(offsets) != total {
		t.Fatalf("received %d offsets, want %d", len(offsets), total)
	}

	for i, got := range offsets {
		if got != int64(i) {
			t.Fatalf("offset[%d] = %d, want %d", i, got, i)
		}
	}
}

func TestConsumerSessionFailKeepsFirstErrorAndCancelsContext(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	session := (&worker{}).newSession(cancel)
	first := errors.New("first fatal error")
	second := errors.New("second fatal error")

	session.fail(first)
	session.fail(second)

	if !errors.Is(session.fatal(), first) {
		t.Fatalf("session.fatal() = %v, want %v", session.fatal(), first)
	}

	if ctx.Err() == nil {
		t.Fatal("session context was not canceled after fail")
	}
}
