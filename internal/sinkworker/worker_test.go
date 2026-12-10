package sinkworker

import (
	"context"
	"errors"
	"log/slog"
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

type testConsumer struct {
	poll    func(context.Context, int) kgo.Fetches
	produce func(context.Context, ...*kgo.Record) kgo.ProduceResults
	commit  func(context.Context, ...*kgo.Record) error
}

func (c *testConsumer) PollRecords(ctx context.Context, maxRecords int) kgo.Fetches {
	return c.poll(ctx, maxRecords)
}

func (*testConsumer) AllowRebalance() {}

func (c *testConsumer) ProduceSync(ctx context.Context, records ...*kgo.Record) kgo.ProduceResults {
	return c.produce(ctx, records...)
}

func (c *testConsumer) CommitRecords(ctx context.Context, records ...*kgo.Record) error {
	return c.commit(ctx, records...)
}

func TestWorkerRetriesWithoutRepeatedDLQ(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()

	const partition = 3
	valid := validTestRecord(t, "team-a", partition, 8)
	bad1 := &kgo.Record{Topic: accesslog.Topic, Partition: partition, Offset: 9, Value: []byte{0xff}}
	bad2 := &kgo.Record{Topic: accesslog.Topic, Partition: partition, Offset: 10, Value: []byte{0xff}}
	var polls, writes, commits int
	var firstWrite time.Time
	var published []int64
	transient := errors.New("temporarily unavailable")
	w := worker{
		redis: testRedis(t), ttl: 15 * time.Minute, logger: slog.New(slog.DiscardHandler),
		writeEvents: func(_ context.Context, events []*alsv1.AccessEvent) error {
			writes++
			if len(events) != 1 || events[0].GetNamespace() != "team-a" {
				t.Errorf("ClickHouse write %d received %v", writes, events)
			}

			if writes == 1 {
				firstWrite = time.Now()
				return transient
			}

			if since := time.Since(firstWrite); since < initialRetry {
				t.Errorf("ClickHouse retried after %s, want at least %s", since, initialRetry)
			}

			return nil
		},
		kafka: &testConsumer{
			poll: func(context.Context, int) kgo.Fetches {
				polls++
				if polls == 1 {
					return testFetches(kgo.FetchPartition{Partition: partition, Records: []*kgo.Record{valid, bad1, bad2}})
				}

				cancel()

				return nil
			},
			produce: func(_ context.Context, records ...*kgo.Record) kgo.ProduceResults {
				if writes != 2 {
					t.Errorf("DLQ publish happened after %d ClickHouse writes, want a confirmed insert first", writes)
				}

				results := make(kgo.ProduceResults, len(records))
				for i, record := range records {
					rejected := new(alsv1.RejectedAccessEvent)
					if err := proto.Unmarshal(record.Value, rejected); err != nil {
						t.Error(err)
					}

					published = append(published, rejected.GetOffset())
					results[i].Record = record
					if len(published) == 2 {
						results[i].Err = transient
					}
				}

				return results
			},
			commit: func(_ context.Context, records ...*kgo.Record) error {
				commits++
				if len(records) != 1 || records[0] != bad2 {
					t.Errorf("committed %v, want only the last partition record", records)
				}

				if commits == 1 {
					return transient
				}

				return nil
			},
		},
	}

	if err := w.run(ctx); err != nil {
		t.Fatal(err)
	}

	if polls != 2 || writes != 2 || commits != 2 {
		t.Errorf("polls = %d, ClickHouse writes = %d, commits = %d, want 2 each", polls, writes, commits)
	}

	if !slices.Equal(published, []int64{9, 10, 10}) {
		t.Errorf("DLQ publications = %v, want [9 10 10], retrying only the unconfirmed DLQ record", published)
	}
}

func TestWorkerProcessesPartitionsConcurrently(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()

	slow := validTestRecord(t, "slow", 0, 14)
	fast := validTestRecord(t, "fast", 1, 25)
	slowStarted, fastCommitted := make(chan struct{}), make(chan struct{})
	w := worker{
		redis: testRedis(t), ttl: 15 * time.Minute, logger: slog.New(slog.DiscardHandler),
		writeEvents: func(ctx context.Context, events []*alsv1.AccessEvent) error {
			switch events[0].GetNamespace() {
			case "slow":
				close(slowStarted)
				select {
				case <-fastCommitted:
				case <-ctx.Done():
					return ctx.Err()
				}
			case "fast":
				select {
				case <-slowStarted:
				case <-ctx.Done():
					return ctx.Err()
				}
			}

			return nil
		},
		kafka: &testConsumer{
			poll: func(context.Context, int) kgo.Fetches {
				return testFetches(
					kgo.FetchPartition{Partition: 0, Records: []*kgo.Record{slow}},
					kgo.FetchPartition{Partition: 1, Records: []*kgo.Record{fast}},
					kgo.FetchPartition{Partition: 2, Err: kerr.RequestTimedOut},
				)
			},
			commit: func(_ context.Context, records ...*kgo.Record) error {
				if records[0] == fast {
					close(fastCommitted)
				}

				return nil
			},
		},
	}

	processed, err := w.poll(ctx)
	if err != nil || ctx.Err() != nil || processed {
		t.Fatalf("poll = (%t, %v), context = %v, want processing alongside transient fetch error", processed, err, ctx.Err())
	}

	select {
	case <-fastCommitted:
	default:
		t.Fatal("fast partition did not commit while slow partition was waiting")
	}
}

func TestWorkerRefreshesDedupWindowOnHit(t *testing.T) {
	server := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: server.Addr()})
	t.Cleanup(func() {
		if err := client.Close(); err != nil {
			t.Error(err)
		}
	})

	const key = "test-access-log-dedup"
	const ttl = 15 * time.Minute
	w := worker{redis: client, ttl: ttl}
	input := []pendingEvent{{key: key}}
	if err := w.markWritten(t.Context(), input); err != nil {
		t.Fatal(err)
	}

	server.FastForward(10 * time.Minute)
	fresh, err := w.unseen(t.Context(), input)
	if err != nil || len(fresh) != 0 || server.TTL(key) != ttl {
		t.Fatalf("dedup hit = (%d fresh, %v, TTL %s), want refreshed 15m", len(fresh), err, server.TTL(key))
	}

	server.FastForward(ttl)
	fresh, err = w.unseen(t.Context(), input)
	if err != nil || len(fresh) != 1 {
		t.Errorf("expired marker = (%d fresh, %v), want one fresh event", len(fresh), err)
	}
}

func testRedis(t *testing.T) *redis.Client {
	t.Helper()

	server := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: server.Addr()})
	t.Cleanup(func() {
		if err := client.Close(); err != nil {
			t.Error(err)
		}
	})

	return client
}

func testFetches(partitions ...kgo.FetchPartition) kgo.Fetches {
	return kgo.Fetches{{Topics: []kgo.FetchTopic{{Topic: accesslog.Topic, Partitions: partitions}}}}
}

func validTestRecord(t *testing.T, namespace string, partition int32, offset int64) *kgo.Record {
	t.Helper()

	event := &alsv1.AccessEvent{
		Namespace: namespace, RequestId: "550e8400-e29b-41d4-a716-446655440000",
		StartTime: timestamppb.New(time.Now().Truncate(time.Millisecond)),
		Payload:   &alsv1.AccessEvent_AccessLog{AccessLog: &alsv1.HTTPAccessLog{StatusCode: 200}},
	}
	value, err := proto.Marshal(event)
	if err != nil {
		t.Fatal(err)
	}

	return &kgo.Record{
		Topic: accesslog.Topic, Partition: partition, Offset: offset, Value: value,
		Key: []byte(accesslog.PartitionKey(namespace, event.GetRequestId())),
	}
}
