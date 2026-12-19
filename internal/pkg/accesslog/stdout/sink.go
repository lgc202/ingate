// Package stdout 提供按 JSON Lines 输出访问日志的 accesslog.Sink 实现，供单机体验与容器标准输出采集使用。
package stdout

import (
	"context"
	"fmt"
	"io"
	"sync"

	"google.golang.org/protobuf/encoding/protojson"

	"github.com/lgc202/ingate/internal/pkg/accesslog"
	alsv1 "github.com/lgc202/ingate/internal/pkg/rpc/gen/als/v1"
)

var _ accesslog.Sink = (*Sink)(nil)

// Sink 将访问日志按 JSON Lines 输出到指定 io.Writer。
type Sink struct {
	mu     sync.Mutex
	writer io.Writer
}

// New 构造按行输出 JSON 的访问日志 Sink。
func New(writer io.Writer) *Sink {
	return &Sink{writer: writer}
}

// WriteBatch 将整批事件逐条编码为 JSON 行写入底层 io.Writer。
func (s *Sink) WriteBatch(ctx context.Context, _ string, events []*alsv1.AccessEvent) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	if len(events) == 0 {
		return nil
	}

	marshaler := protojson.MarshalOptions{UseProtoNames: true}

	s.mu.Lock()
	defer s.mu.Unlock()

	for _, event := range events {
		line, err := marshaler.Marshal(event)
		if err != nil {
			return fmt.Errorf("marshal access log JSON: %w", err)
		}

		line = append(line, '\n')
		if _, err := s.writer.Write(line); err != nil {
			return fmt.Errorf("write access log line: %w", err)
		}
	}

	return nil
}
