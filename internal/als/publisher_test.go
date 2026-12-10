package als

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/twmb/franz-go/pkg/kgo"

	"github.com/lgc202/ingate/internal/pkg/accesslog"
)

type testDelivery struct {
	record *kgo.Record
	finish func(error)
}

func TestPublisherPipelinesMultipleBatchesWithoutSpilling(t *testing.T) {
	p, deliveries := startTestPublisher(t, newTestSpool(t, 1<<20))
	batch := make([]*kgo.Record, accesslog.MaxBatchSize)
	for i := range batch {
		batch[i] = &kgo.Record{Key: []byte("key"), Value: []byte("event")}
	}

	for range 3 {
		if !p.enqueue(batch) {
			t.Fatal("publisher rejected a batch below the memory limit")
		}
	}

	// 不确认第一批。停等实现无法交出第二、第三批。
	var inFlight []testDelivery
	for range 3 * accesslog.MaxBatchSize {
		inFlight = append(inFlight, nextTestDelivery(t, deliveries))
	}

	if depth := p.spool.queue.Depth(); depth != 0 {
		t.Errorf("healthy pipeline wrote %d records to disk", depth)
	}

	for _, delivery := range inFlight {
		delivery.finish(nil)
	}
}

func TestPublisherSpillsAtInFlightLimit(t *testing.T) {
	p, deliveries := startTestPublisher(t, newTestSpool(t, 1<<20))
	batch := make([]*kgo.Record, accesslog.MaxBatchSize)
	for i := range batch {
		batch[i] = &kgo.Record{Key: []byte("key"), Value: []byte("event")}
	}

	for range maxInFlight/accesslog.MaxBatchSize + 1 {
		if !p.enqueue(batch) {
			t.Fatal("publisher rejected a batch before reaching the input queue limit")
		}
	}

	var inFlight []testDelivery
	for range maxInFlight {
		inFlight = append(inFlight, nextTestDelivery(t, deliveries))
	}

	deadline := time.After(5 * time.Second)
	ticker := time.NewTicker(5 * time.Millisecond)
	defer ticker.Stop()

	for p.spool.queue.Depth() == 0 {
		select {
		case <-deadline:
			t.Fatal("publisher did not spill the batch after exhausting the in-flight budget")
		case <-ticker.C:
		}
	}

	for _, delivery := range inFlight {
		delivery.finish(nil)
	}

	for range accesslog.MaxBatchSize {
		nextTestDelivery(t, deliveries).finish(nil)
	}
}

func TestPublisherRetriesUnconfirmedDiskRecords(t *testing.T) {
	queue := newTestSpool(t, 1<<20)
	saveSpool(t, queue, []*kgo.Record{
		{Key: []byte("key"), Value: []byte("first")},
		{Key: []byte("key"), Value: []byte("second")},
	})

	_, deliveries := startTestPublisher(t, queue)
	first := nextTestDelivery(t, deliveries)
	second := nextTestDelivery(t, deliveries)
	first.finish(nil)
	second.finish(errors.New("Kafka unavailable"))

	retry := nextTestDelivery(t, deliveries)
	if got := string(retry.record.Value); got != "second" {
		t.Errorf("replayed %q, want only the unconfirmed second record", got)
	}

	retry.finish(nil)
}

func TestPublisherPersistsUnconfirmedRecordsAtShutdown(t *testing.T) {
	queue := newTestSpool(t, 1<<20)
	deliveries := make(chan testDelivery, 1)
	p := newTestPublisher(queue, deliveries)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	done := make(chan error, 1)
	go func() { done <- p.run(ctx) }()

	if !p.enqueue([]*kgo.Record{{Key: []byte("key"), Value: []byte("unconfirmed")}}) {
		t.Fatal("publisher rejected an empty queue")
	}

	nextTestDelivery(t, deliveries)
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("publisher did not exit after cancellation")
	}

	got, err := queue.peek(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	if len(got) != 1 || string(got[0].Value) != "unconfirmed" {
		t.Fatalf("shutdown spool = %v, want the unconfirmed Kafka record", got)
	}

	if p.enqueue([]*kgo.Record{{Key: []byte("late")}}) {
		t.Error("publisher accepted a record after its shutdown drain")
	}
}

func startTestPublisher(t *testing.T, queue *spool) (*publisher, <-chan testDelivery) {
	t.Helper()

	deliveries := make(chan testDelivery, maxInFlight)
	p := newTestPublisher(queue, deliveries)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- p.run(ctx) }()

	t.Cleanup(func() {
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Error(err)
			}
		case <-time.After(5 * time.Second):
			t.Error("publisher did not exit after cancellation")
		}
	})

	return p, deliveries
}

func newTestPublisher(queue *spool, deliveries chan<- testDelivery) *publisher {
	return &publisher{
		spool: queue, logger: slog.New(slog.DiscardHandler), queue: make(chan []*kgo.Record, memoryBatches),
		produce: func(ctx context.Context, record *kgo.Record, done func(*kgo.Record, error)) {
			var once sync.Once
			complete := func(err error) { once.Do(func() { done(record, err) }) }
			stop := context.AfterFunc(ctx, func() { complete(ctx.Err()) })
			deliveries <- testDelivery{record: record, finish: func(err error) {
				stop()
				complete(err)
			}}
		},
	}
}

func nextTestDelivery(t *testing.T, deliveries <-chan testDelivery) testDelivery {
	t.Helper()

	select {
	case delivery := <-deliveries:
		return delivery
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for Kafka submission")

		return testDelivery{}
	}
}
