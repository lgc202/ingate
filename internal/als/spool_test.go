package als

import (
	"bytes"
	"encoding/binary"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/twmb/franz-go/pkg/kgo"

	"github.com/lgc202/ingate/internal/pkg/accesslog"
)

func TestSpoolRecoversBinaryRecords(t *testing.T) {
	path := filepath.Join(t.TempDir(), "queue")
	queue, err := openSpool(path, 1024, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}

	record := &kgo.Record{Key: []byte{'a', 0, 'b'}, Value: []byte{0, 0xff, 0}}
	saveSpool(t, queue, []*kgo.Record{record})
	if err := queue.queue.Close(); err != nil {
		t.Fatal(err)
	}

	if err := os.Chmod(path, 0o770); err != nil {
		t.Fatal(err)
	}

	reopened, err := openSpool(path, 1024, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { closeSpool(t, reopened) })

	got, err := reopened.peek(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	if len(got) != 1 {
		t.Fatalf("recovered %d records, want 1", len(got))
	}

	if got[0].Topic != accesslog.Topic || !bytes.Equal(got[0].Key, record.Key) || !bytes.Equal(got[0].Value, record.Value) {
		t.Errorf("binary record did not round-trip: %v", got[0])
	}
}

func TestSpoolBoundsAndReclaimsSegments(t *testing.T) {
	const keySize = maxSpoolKeyBytes - 3
	const frame = diskQueueFrameBytes + spoolRecordLength + spoolHeaderBytes + keySize + accesslog.MaxEventBytes
	const limit = 4 * minRotatingSegment
	queue := newTestSpool(t, limit)
	record := &kgo.Record{Key: make([]byte, keySize), Value: make([]byte, accesslog.MaxEventBytes)}
	records := make([]*kgo.Record, 9)
	for i := range records {
		records[i] = record
	}

	saved, err := queue.save(records)
	if !errors.Is(err, errSpoolFull) || saved != 8 {
		t.Fatalf("save = (%d, %v), want 8 records and full queue", saved, err)
	}

	used, err := queue.segmentBytes()
	if err != nil {
		t.Fatal(err)
	}

	if used != 8*frame || used > limit {
		t.Fatalf("segment bytes = %d, want %d within %d", used, 8*frame, limit)
	}

	for range 8 {
		batch, err := queue.peek(t.Context())
		if err != nil || len(batch) != 1 {
			t.Fatalf("queue peek = (%d records, %v), want 1", len(batch), err)
		}

		if err := queue.ack(t.Context()); err != nil {
			t.Fatal(err)
		}
	}

	if depth := queue.queue.Depth(); depth != 0 {
		t.Fatalf("queue depth = %d after drain, want 0", depth)
	}

	remaining, err := queue.segmentBytes()
	if err != nil {
		t.Fatal(err)
	}

	if remaining > minRotatingSegment {
		t.Errorf("remaining data = %d bytes, want at most the current segment", remaining)
	}

	saveSpool(t, queue, records[:1])
	remaining, err = queue.segmentBytes()
	if err != nil {
		t.Fatal(err)
	}

	if remaining != frame {
		t.Errorf("segment bytes after reusing empty queue = %d, want %d", remaining, frame)
	}
}

func TestSpoolPeekKeepsUnacknowledgedBatchOnDisk(t *testing.T) {
	path := filepath.Join(t.TempDir(), "queue")
	queue, err := openSpool(path, 1024, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}

	saveSpool(t, queue, []*kgo.Record{{Value: []byte("first")}, {Value: []byte("second")}})
	peeked, err := queue.peek(t.Context())
	if err != nil || len(peeked) != 2 {
		t.Errorf("peek before restart = (%d records, %v), want 2", len(peeked), err)
	}

	if err := queue.queue.Close(); err != nil {
		t.Fatal(err)
	}

	reopened, err := openSpool(path, 1024, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { closeSpool(t, reopened) })
	replayed, err := reopened.peek(t.Context())
	if err != nil || len(replayed) != 2 {
		t.Fatalf("peek after restart = (%d records, %v), want 2", len(replayed), err)
	}

	if string(replayed[0].Value) != "first" || string(replayed[1].Value) != "second" {
		t.Errorf("peek after restart returned unexpected values: %v", replayed)
	}
}

func TestSpoolEncodingUsesBatchByteLimit(t *testing.T) {
	records := make([]*kgo.Record, accesslog.MaxBatchSize+1)
	for i := range records {
		records[i] = &kgo.Record{Value: []byte("event")}
	}

	records[0] = &kgo.Record{Key: make([]byte, maxSpoolKeyBytes+1), Value: make([]byte, accesslog.MaxEventBytes+1)}

	data, count := encodeSpoolBatch(records, maxSpoolBatchBytes)
	if count != len(records) {
		t.Fatalf("encoded %d records, want %d within the byte limit", count, len(records))
	}

	got, err := decodeSpoolBatch(data)
	if err != nil || len(got) != count || !bytes.Equal(got[0].Key, records[0].Key) || !bytes.Equal(got[0].Value, records[0].Value) {
		t.Fatalf("decodeSpoolBatch() returned %d records and error %v, want %d records with the original key and value", len(got), err, count)
	}
}

func TestSpoolRejectsOutOfBoundsLengths(t *testing.T) {
	for _, tt := range []struct {
		name string
		size uint32
		key  uint32
	}{
		{name: "record shorter than its header", size: spoolHeaderBytes - 1},
		{name: "record longer than the frame", size: spoolHeaderBytes + 1},
		{name: "key longer than the content", size: spoolHeaderBytes, key: 1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			data := binary.BigEndian.AppendUint32(nil, tt.size)
			data = binary.BigEndian.AppendUint32(data, tt.key)

			if _, err := decodeSpoolBatch(data); !errors.Is(err, errCorruptSpoolBatch) {
				t.Errorf("decodeSpoolBatch() error = %v, want errCorruptSpoolBatch", err)
			}
		})
	}
}

func TestSpoolSkipsCorruptBatchAndPreservesFollowingBatch(t *testing.T) {
	queue := newTestSpool(t, 1<<20)
	if err := queue.queue.Put([]byte{0xff, 0xff, 0xff, 0xff, 0x00, 0x00, 0x00, 0x00}); err != nil {
		t.Fatal(err)
	}

	saveSpool(t, queue, []*kgo.Record{{Key: []byte("k"), Value: []byte("valid")}})

	if _, err := queue.peek(t.Context()); !errors.Is(err, errCorruptSpoolBatch) {
		t.Fatalf("peek(corrupt) error = %v, want errCorruptSpoolBatch", err)
	}

	if err := queue.ack(t.Context()); err != nil {
		t.Fatal(err)
	}

	got, err := queue.peek(t.Context())
	if err != nil || len(got) != 1 || string(got[0].Value) != "valid" {
		t.Fatalf("peek(after skipping corrupt) = (%v, %v), want single valid record", got, err)
	}
}

func TestSpoolRejectsLegacyFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "queue.db")
	if err := os.WriteFile(path, []byte("legacy data"), 0o600); err != nil {
		t.Fatal(err)
	}

	if queue, err := openSpool(path, 1024, slog.New(slog.DiscardHandler)); err == nil {
		closeSpool(t, queue)
		t.Fatal("opened a legacy spool file as a directory")
	}
}

func newTestSpool(t *testing.T, limit uint64) *spool {
	t.Helper()

	queue, err := openSpool(filepath.Join(t.TempDir(), "queue"), limit, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { closeSpool(t, queue) })

	return queue
}

func closeSpool(t *testing.T, queue *spool) {
	t.Helper()

	if err := queue.queue.Close(); err != nil {
		t.Error(err)
	}
}

func saveSpool(t *testing.T, queue *spool, records []*kgo.Record) {
	t.Helper()

	saved, err := queue.save(records)
	if err != nil || saved != len(records) {
		t.Fatalf("save = (%d, %v), want %d records", saved, err, len(records))
	}
}
