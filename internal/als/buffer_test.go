package als

import (
	"slices"
	"sync"
	"testing"

	"github.com/twmb/franz-go/pkg/kgo"
)

func TestMemoryBufferEnforcesRecordAndByteLimits(t *testing.T) {
	buf := newMemoryBuffer(3, 10)
	r1 := &kgo.Record{Key: []byte("a"), Value: []byte("123")} // 4B
	r2 := &kgo.Record{Key: []byte("b"), Value: []byte("456")} // 4B
	r3 := &kgo.Record{Key: []byte("c"), Value: []byte("789")} // 4B
	r4 := &kgo.Record{Key: []byte("d"), Value: []byte("x")}   // 2B

	if !buf.enqueue([]*kgo.Record{r1, r2}) {
		t.Fatal("enqueue within record and byte limits failed")
	}

	// 字节超限（8 + 4 > 10）应原子拒收。
	if buf.enqueue([]*kgo.Record{r3}) {
		t.Fatal("enqueue exceeding byte limit unexpectedly succeeded")
	}

	// 恰好 10B、3 条应成功。
	if !buf.enqueue([]*kgo.Record{r4}) {
		t.Fatal("enqueue at exact limits failed")
	}

	// 条数超限（3 + 1 > 3）应拒收。
	if buf.enqueue([]*kgo.Record{{}}) {
		t.Fatal("enqueue exceeding record limit unexpectedly succeeded")
	}

	first := buf.take(2)
	if !slices.Equal(first, []*kgo.Record{r1, r2}) || !buf.hasRecords() {
		t.Fatalf("first take = %v (hasRecords=%v), want [r1,r2] with remaining", first, buf.hasRecords())
	}

	// 释放空间后，之前因字节超限被拒的记录应能入队。
	if !buf.enqueue([]*kgo.Record{r3}) {
		t.Fatal("enqueue after freeing buffer space failed")
	}

	rest := buf.take(10)
	if !slices.Equal(rest, []*kgo.Record{r4, r3}) || buf.hasRecords() {
		t.Fatalf("second take = %v (hasRecords=%v), want [r4,r3] and empty", rest, buf.hasRecords())
	}
}

func TestMemoryBufferCloseAndDrainRejectsLateEnqueue(t *testing.T) {
	buf := newMemoryBuffer(8, 1024)
	r1 := &kgo.Record{Value: []byte("one")}
	r2 := &kgo.Record{Value: []byte("two")}
	if !buf.enqueue([]*kgo.Record{r1, r2}) {
		t.Fatal("enqueue failed")
	}

	drained := buf.closeAndDrain()
	if !slices.Equal(drained, []*kgo.Record{r1, r2}) {
		t.Fatalf("closeAndDrain = %v, want [one, two]", drained)
	}

	if buf.enqueue([]*kgo.Record{{Value: []byte("late")}}) {
		t.Fatal("closed buffer accepted late enqueue")
	}
}

func TestMemoryBufferConcurrentEnqueueAndTake(t *testing.T) {
	const (
		producers = 4
		perWorker = 100
		total     = producers * perWorker
	)

	buf := newMemoryBuffer(total, total*16)
	done := make(chan int, 1)
	go func() {
		received := 0
		for received < total {
			batch := buf.take(16)
			if len(batch) > 0 {
				received += len(batch)
				continue
			}

			<-buf.notify
		}

		done <- received
	}()

	var wg sync.WaitGroup
	for range producers {
		wg.Go(func() {
			for range perWorker {
				if !buf.enqueue([]*kgo.Record{{Key: []byte("k"), Value: []byte("v")}}) {
					t.Error("enqueue unexpectedly rejected within total budget")
				}
			}
		})
	}

	wg.Wait()
	if got := <-done; got != total {
		t.Fatalf("received %d records, want %d", got, total)
	}
}
