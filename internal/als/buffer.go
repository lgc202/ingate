package als

import (
	"slices"
	"sync"

	"github.com/twmb/franz-go/pkg/kgo"

	"github.com/lgc202/ingate/internal/pkg/accesslog"
)

const (
	maxMemoryRecords = 32 * accesslog.MaxBatchSize
	maxMemoryBytes   = 16 << 20
)

// memoryBuffer 按记录条数与字节数限制待投递日志的内存占用，
// 支持多协程非阻塞原子入队、发送协程批量取出以及关机封口排空。
type memoryBuffer struct {
	maxRecords int
	maxBytes   int
	notify     chan struct{}

	mu      sync.Mutex
	records []*kgo.Record
	bytes   int
	closed  bool
}

func newMemoryBuffer(maxRecords, maxBytes int) *memoryBuffer {
	return &memoryBuffer{
		maxRecords: maxRecords,
		maxBytes:   maxBytes,
		notify:     make(chan struct{}, 1),
	}
}

// enqueue 原子接收整批记录；若缓冲区已关闭或超出条数/字节预算则返回 false。
func (b *memoryBuffer) enqueue(records []*kgo.Record) bool {
	if len(records) == 0 {
		return true
	}

	size := recordsBytes(records)

	b.mu.Lock()
	if b.closed || len(b.records)+len(records) > b.maxRecords || b.bytes+size > b.maxBytes {
		b.mu.Unlock()
		return false
	}

	b.records = append(b.records, records...)
	b.bytes += size
	b.mu.Unlock()

	b.signal()

	return true
}

// take 从队首取出最多 limit 条记录；若仍有剩余记录则重新触发通知信号。
func (b *memoryBuffer) take(limit int) []*kgo.Record {
	if limit <= 0 {
		return nil
	}

	b.mu.Lock()
	n := len(b.records)
	if n == 0 {
		b.mu.Unlock()
		return nil
	}

	take := min(n, limit)
	var batch []*kgo.Record
	if take == n {
		batch = b.records
		b.records = nil
		b.bytes = 0
	} else {
		batch = slices.Clone(b.records[:take])
		b.bytes -= recordsBytes(batch)
		remaining := copy(b.records, b.records[take:])
		clear(b.records[remaining:])
		b.records = b.records[:remaining]
	}

	hasMore := len(b.records) > 0
	b.mu.Unlock()

	if hasMore {
		b.signal()
	}

	return batch
}

func (b *memoryBuffer) hasRecords() bool {
	b.mu.Lock()
	defer b.mu.Unlock()

	return len(b.records) > 0
}

// closeAndDrain 封闭入队入口并一次性取出全部尚未消费的记录。
func (b *memoryBuffer) closeAndDrain() []*kgo.Record {
	b.mu.Lock()
	b.closed = true
	remaining := b.records
	b.records = nil
	b.bytes = 0
	b.mu.Unlock()

	return remaining
}

func (b *memoryBuffer) signal() {
	select {
	case b.notify <- struct{}{}:
	default:
	}
}

func recordsBytes(records []*kgo.Record) int {
	total := 0
	for _, record := range records {
		total += len(record.Key) + len(record.Value)
	}

	return total
}
