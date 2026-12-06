package als

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/twmb/franz-go/pkg/kgo"
	bolt "go.etcd.io/bbolt"

	"github.com/lgc202/ingate/internal/pkg/accesslog"
)

var spoolBucket = []byte("records")

// spool 由发送协程独占。键 0 保存负载字节数，其他键按序号保存待重传消息。
type spool struct {
	db     *bolt.DB
	limit  uint64
	queued uint64
}

type queuedRecord struct {
	id     uint64
	record *kgo.Record
}

func openSpool(path string, limit uint64) (*spool, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, fmt.Errorf("create log queue directory: %w", err)
	}

	db, err := bolt.Open(path, 0o600, &bolt.Options{Timeout: time.Second})
	if err != nil {
		return nil, fmt.Errorf("open log queue: %w", err)
	}

	queue := &spool{db: db, limit: limit}
	err = db.Update(func(tx *bolt.Tx) error {
		bucket, err := tx.CreateBucketIfNotExists(spoolBucket)
		if err != nil {
			return err
		}

		size := bucket.Get(spoolKey(0))
		if size == nil {
			return bucket.Put(spoolKey(0), spoolKey(0))
		}

		if len(size) != 8 {
			return errors.New("invalid log queue size")
		}

		queue.queued = binary.BigEndian.Uint64(size)

		return nil
	})
	if err != nil {
		return nil, errors.Join(fmt.Errorf("initialize log queue: %w", err), db.Close())
	}

	return queue, nil
}

func (s *spool) save(records []*kgo.Record) error {
	var size uint64
	for _, record := range records {
		size += uint64(len(record.Key) + len(record.Value) + 1)
	}

	if size > s.limit || s.queued > s.limit-size {
		return errors.New("log disk queue is full")
	}

	err := s.db.Update(func(tx *bolt.Tx) error {
		bucket := tx.Bucket(spoolBucket)
		for _, record := range records {
			id, err := bucket.NextSequence()
			if err != nil {
				return err
			}

			value := make([]byte, 0, len(record.Key)+len(record.Value)+1)
			value = append(value, record.Key...)
			value = append(value, 0)
			value = append(value, record.Value...)
			if err := bucket.Put(spoolKey(id), value); err != nil {
				return err
			}
		}

		return bucket.Put(spoolKey(0), spoolKey(s.queued+size))
	})
	if err != nil {
		return fmt.Errorf("save log queue batch: %w", err)
	}

	s.queued += size

	return nil
}

func (s *spool) oldest() ([]queuedRecord, error) {
	records := make([]queuedRecord, 0, accesslog.MaxBatchSize)
	err := s.db.View(func(tx *bolt.Tx) error {
		cursor := tx.Bucket(spoolBucket).Cursor()
		for key, value := cursor.Seek(spoolKey(1)); key != nil && len(records) < cap(records); key, value = cursor.Next() {
			partKey, payload, ok := bytes.Cut(value, []byte{0})
			if !ok || len(key) != 8 || len(partKey) == 0 || len(payload) == 0 {
				return errors.New("invalid stored access log")
			}

			records = append(records, queuedRecord{
				id: binary.BigEndian.Uint64(key),
				record: &kgo.Record{
					Topic: accesslog.Topic,
					Key:   bytes.Clone(partKey),
					Value: bytes.Clone(payload),
				},
			})
		}

		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("read log queue batch: %w", err)
	}

	return records, nil
}

func (s *spool) remove(ids []uint64) error {
	remaining := s.queued
	err := s.db.Update(func(tx *bolt.Tx) error {
		bucket := tx.Bucket(spoolBucket)
		for _, id := range ids {
			key := spoolKey(id)
			remaining -= uint64(len(bucket.Get(key)))
			if err := bucket.Delete(key); err != nil {
				return err
			}
		}

		return bucket.Put(spoolKey(0), spoolKey(remaining))
	})
	if err != nil {
		return fmt.Errorf("delete delivered log queue entries: %w", err)
	}

	s.queued = remaining

	return nil
}

func spoolKey(value uint64) []byte {
	return binary.BigEndian.AppendUint64(nil, value)
}
