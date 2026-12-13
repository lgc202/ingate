package als

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"time"

	"github.com/nsqio/go-diskqueue"
	"github.com/twmb/franz-go/pkg/kgo"

	"github.com/lgc202/ingate/internal/pkg/accesslog"
)

const (
	spoolName           = "access-logs"
	spoolSegmentBytes   = 8 << 20
	spoolSyncEvery      = 32
	spoolSyncTimeout    = time.Second
	spoolIOTimeout      = time.Second
	spoolHeaderBytes    = 4           // uint32 key length
	spoolRecordLength   = 4           // uint32 record length within the queue batch
	diskQueueFrameBytes = 4           // go-diskqueue int32 message length
	maxSpoolKeyBytes    = 63 + 1 + 36 // DNS label, separator, UUID
	maxSpoolRecordBytes = spoolHeaderBytes + maxSpoolKeyBytes + accesslog.MaxEventBytes
	maxSpoolBatchBytes  = accesslog.MaxBatchSize * (spoolRecordLength + maxSpoolRecordBytes)
	minRotatingSegment  = 2 * (diskQueueFrameBytes + spoolRecordLength + maxSpoolRecordBytes)
)

var (
	errSpoolFull         = errors.New("access log disk queue is full")
	errCorruptSpoolBatch = errors.New("corrupt access log queue batch")
)

// spool 由发送协程独占。磁盘预算包含尚未清理的分段和损坏分段。
type spool struct {
	queue          diskqueue.Interface
	path           string
	limit          uint64
	batchSizeLimit uint64
}

func openSpool(path string, limit uint64, logger *slog.Logger) (*spool, error) {
	if err := os.MkdirAll(path, 0o700); err != nil {
		return nil, fmt.Errorf("create access log queue directory: %w", err)
	}

	info, err := os.Lstat(path)
	if err != nil {
		return nil, fmt.Errorf("inspect access log queue directory: %w", err)
	}

	if !info.IsDir() {
		return nil, fmt.Errorf("access log queue path %q is not a directory", path)
	}

	segmentSize := min(limit, spoolSegmentBytes, max(limit/4, minRotatingSegment))
	batchSizeLimit := segmentSize
	if segmentSize < limit {
		// 分段至少容纳两个批次。库在首批已被预读、直接跨段写下一批时
		// 可能把已消费分段的正常 EOF 当成损坏并留在磁盘。
		batchSizeLimit /= 2
	}

	queue := diskqueue.New(spoolName, path, int64(segmentSize), spoolRecordLength+spoolHeaderBytes, maxSpoolBatchBytes,
		spoolSyncEvery, spoolSyncTimeout, func(level diskqueue.LogLevel, format string, args ...any) {
			switch level {
			case diskqueue.DEBUG, diskqueue.INFO:
				logger.Debug(fmt.Sprintf(format, args...))
			case diskqueue.WARN:
				logger.Warn(fmt.Sprintf(format, args...))
			default:
				logger.Error(fmt.Sprintf(format, args...))
			}
		})

	return &spool{queue: queue, path: path, limit: limit, batchSizeLimit: batchSizeLimit}, nil
}

func (s *spool) close() error {
	return s.queue.Close()
}

func (s *spool) hasBacklog() bool {
	return s.queue.Depth() > 0
}

// save 返回实际加入队列的前缀长度。剩余记录由调用方保留以便重试。
func (s *spool) save(records []*kgo.Record) (int, error) {
	// 库自动删除已经轮转的分段。空队列再次写入前回收末段。
	if s.queue.Depth() == 0 {
		if err := s.queue.Empty(); err != nil {
			return 0, fmt.Errorf("reclaim access log queue tail: %w", err)
		}
	}

	used, err := s.segmentBytes()
	if err != nil {
		return 0, err
	}

	saved := 0
	for saved < len(records) {
		available := min(s.batchSizeLimit, s.limit-min(used, s.limit))
		if available <= diskQueueFrameBytes {
			return saved, errSpoolFull
		}

		prefix := records[saved:min(saved+accesslog.MaxBatchSize, len(records))]
		data, count := encodeSpoolBatch(prefix, int(available)-diskQueueFrameBytes)
		if count == 0 {
			return saved, errSpoolFull
		}

		if err := s.queue.Put(data); err != nil {
			return saved, fmt.Errorf("write access log queue: %w", err)
		}

		saved += count
		used += uint64(diskQueueFrameBytes + len(data))
	}

	return saved, nil
}

func (s *spool) peek(ctx context.Context) ([]*kgo.Record, error) {
	ctx, cancel := context.WithTimeout(ctx, spoolIOTimeout)
	defer cancel()

	select {
	case data := <-s.queue.PeekChan():
		return decodeSpoolBatch(data)
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (s *spool) ack(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, spoolIOTimeout)
	defer cancel()

	select {
	case <-s.queue.ReadChan():
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (s *spool) segmentBytes() (uint64, error) {
	files, err := os.ReadDir(s.path)
	if err != nil {
		return 0, fmt.Errorf("list access log queue segments: %w", err)
	}

	var used uint64
	for _, file := range files {
		name := file.Name()
		if !strings.HasPrefix(name, spoolName+".diskqueue.") ||
			(!strings.HasSuffix(name, ".dat") && !strings.HasSuffix(name, ".dat.bad")) ||
			name == spoolName+".diskqueue.meta.dat" {
			continue
		}

		info, err := file.Info()
		if err != nil {
			return 0, fmt.Errorf("inspect access log queue segment: %w", err)
		}

		used += uint64(info.Size())
	}

	return used, nil
}

func encodeSpoolBatch(records []*kgo.Record, limit int) ([]byte, int) {
	size := 0
	for i, record := range records {
		recordSize := spoolHeaderBytes + len(record.Key) + len(record.Value)
		if size+spoolRecordLength+recordSize > limit {
			records = records[:i]
			break
		}

		size += spoolRecordLength + recordSize
	}

	data := make([]byte, 0, size)
	for _, record := range records {
		data = binary.BigEndian.AppendUint32(data, uint32(spoolHeaderBytes+len(record.Key)+len(record.Value)))
		data = binary.BigEndian.AppendUint32(data, uint32(len(record.Key)))
		data = append(data, record.Key...)
		data = append(data, record.Value...)
	}

	return data, len(records)
}

func decodeSpoolBatch(data []byte) ([]*kgo.Record, error) {
	var records []*kgo.Record
	for len(data) >= spoolRecordLength {
		size := int(binary.BigEndian.Uint32(data))
		data = data[spoolRecordLength:]
		if size < spoolHeaderBytes || size > len(data) {
			return nil, fmt.Errorf("%w: invalid record length", errCorruptSpoolBatch)
		}

		keySize := int(binary.BigEndian.Uint32(data))
		content := data[spoolHeaderBytes:size]
		if keySize < 0 || keySize > len(content) {
			return nil, fmt.Errorf("%w: invalid key length", errCorruptSpoolBatch)
		}

		records = append(records, &kgo.Record{
			Topic: accesslog.Topic, Key: content[:keySize:keySize], Value: content[keySize:len(content):len(content)],
		})
		data = data[size:]
	}

	if len(data) != 0 || len(records) == 0 {
		return nil, fmt.Errorf("%w: truncated or empty batch", errCorruptSpoolBatch)
	}

	return records, nil
}
