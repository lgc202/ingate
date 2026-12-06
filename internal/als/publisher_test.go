package als

import (
	"context"
	"io"
	"log/slog"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"

	"github.com/twmb/franz-go/pkg/kgo"
	bolt "go.etcd.io/bbolt"
)

func TestPublisherSpoolsNewBatchWhileReplayIsInFlight(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		queue := publisherSpool(t, 100)
		old := &kgo.Record{Key: []byte("test"), Value: []byte("old")}
		if err := queue.save([]*kgo.Record{old}); err != nil {
			t.Fatal(err)
		}

		acks := make(chan func(), 2)
		p := publisher{
			spool: queue, logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
			queue: make(chan []*kgo.Record, memoryBatches),
			produce: func(_ context.Context, record *kgo.Record, done func(*kgo.Record, error)) {
				acks <- func() { done(record, nil) }
			},
		}
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan error, 1)
		go func() { done <- p.run(ctx) }()

		defer func() {
			cancel()
			for {
				select {
				case ack := <-acks:
					ack()
				case err := <-done:
					if err != nil {
						t.Errorf("publisher shutdown error = %v, want nil", err)
					}

					return
				}
			}
		}()

		first := <-acks
		fresh := &kgo.Record{Key: []byte("test"), Value: []byte("new")}
		p.queue <- []*kgo.Record{fresh}
		synctest.Wait()

		entries, err := queue.oldest()
		first()
		if err != nil {
			t.Fatal(err)
		}

		if len(entries) != 2 || string(entries[1].record.Value) != "new" {
			t.Errorf("spool during replay = %v, want old and new records", entries)
		}
	})
}

func TestPublisherSendsWhenBatchDoesNotFitDisk(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		queue := publisherSpool(t, 1)
		records := make(chan *kgo.Record, memoryBatches)
		p := publisher{
			spool: queue, logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
			queue: make(chan []*kgo.Record, memoryBatches),
			produce: func(_ context.Context, record *kgo.Record, done func(*kgo.Record, error)) {
				records <- record
				done(record, nil)
			},
		}
		for range memoryBatches {
			p.queue <- []*kgo.Record{{Key: []byte("test"), Value: []byte("event")}}
		}

		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan error, 1)
		go func() { done <- p.run(ctx) }()
		synctest.Wait()

		sent := len(records)
		cancel()
		if err := <-done; err != nil {
			t.Errorf("publisher shutdown error = %v, want nil", err)
		}

		if sent != memoryBatches {
			t.Errorf("sent batches after disk capacity failure = %d, want %d", sent, memoryBatches)
		}
	})
}

func TestPublisherKeepsLowVolumeInMemoryWhileAwaitingConfirmation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		queue := publisherSpool(t, 100)
		deliveries := make(chan func(), 2)
		p := publisher{
			spool: queue, logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
			queue: make(chan []*kgo.Record, memoryBatches),
			produce: func(_ context.Context, record *kgo.Record, done func(*kgo.Record, error)) {
				deliveries <- func() { done(record, nil) }
			},
		}
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		done := make(chan error, 1)
		go func() { done <- p.run(ctx) }()

		p.enqueue([]*kgo.Record{{Key: []byte("test"), Value: []byte("first")}})
		confirmFirst := <-deliveries
		p.enqueue([]*kgo.Record{{Key: []byte("test"), Value: []byte("second")}})
		synctest.Wait()

		if queue.queued != 0 {
			t.Errorf("queued bytes = %d, want no disk writes while healthy and below high water", queue.queued)
		}

		confirmFirst()
		(<-deliveries)()
		cancel()
		if err := <-done; err != nil {
			t.Errorf("publisher shutdown error = %v, want nil", err)
		}
	})
}

func TestPublisherDoesNotResendAfterDiskDeletionFails(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		queue := publisherSpool(t, 100)
		if err := queue.save([]*kgo.Record{{Key: []byte("test"), Value: []byte("event")}}); err != nil {
			t.Fatal(err)
		}

		path := queue.db.Path()
		if err := queue.db.Close(); err != nil {
			t.Fatal(err)
		}

		readOnly, err := bolt.Open(path, 0o600, &bolt.Options{ReadOnly: true})
		if err != nil {
			t.Fatal(err)
		}

		queue.db = readOnly
		sent := 0
		p := publisher{
			spool: queue, logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
			queue: make(chan []*kgo.Record, memoryBatches),
			produce: func(_ context.Context, record *kgo.Record, done func(*kgo.Record, error)) {
				sent++
				done(record, nil)
			},
		}
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan error, 1)
		go func() { done <- p.run(ctx) }()
		time.Sleep(3 * retryDelay)
		cancel()

		if err := <-done; err == nil {
			t.Error("publisher shutdown succeeded while confirmed records could not be removed")
		}

		if sent != 1 {
			t.Errorf("sent %d records, want the original delivery only", sent)
		}
	})
}

func publisherSpool(t *testing.T, size uint64) *spool {
	t.Helper()

	queue, err := openSpool(filepath.Join(t.TempDir(), "queue.db"), size)
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() {
		if err := queue.db.Close(); err != nil {
			t.Error(err)
		}
	})

	return queue
}
