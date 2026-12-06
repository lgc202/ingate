package als

import (
	"path/filepath"
	"testing"

	"github.com/twmb/franz-go/pkg/kgo"
)

func TestSpoolRetainsUnconfirmedRecords(t *testing.T) {
	path := filepath.Join(t.TempDir(), "queue.db")
	queue, err := openSpool(path, 11)
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() {
		if queue.db != nil {
			if err := queue.db.Close(); err != nil {
				t.Error(err)
			}
		}
	})

	records := []*kgo.Record{
		{Key: []byte("a"), Value: []byte("first")},
		{Key: []byte("b"), Value: []byte("xx")},
	}
	if err := queue.save(records); err != nil {
		t.Fatal(err)
	}

	if err := queue.save(records[:1]); err == nil {
		t.Fatal("a full disk queue accepted another batch")
	}

	entries, err := queue.oldest()
	if err != nil {
		t.Fatal(err)
	}

	if len(entries) != 2 || string(entries[0].record.Value) != "first" {
		t.Fatalf("oldest entries did not preserve FIFO order: %v", entries)
	}

	if err := queue.remove([]uint64{entries[0].id}); err != nil {
		t.Fatal(err)
	}

	if err := queue.db.Close(); err != nil {
		t.Fatal(err)
	}

	queue.db = nil
	reopened, err := openSpool(path, 11)
	if err != nil {
		t.Fatal(err)
	}

	queue = reopened
	entries, err = queue.oldest()
	if err != nil {
		t.Fatal(err)
	}

	if len(entries) != 1 || string(entries[0].record.Key) != "b" ||
		string(entries[0].record.Value) != "xx" || queue.queued != 4 {
		t.Fatalf("reopened disk queue = %v, size %d; want only the unconfirmed entry", entries, queue.queued)
	}
}
