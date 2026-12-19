package accesslog

import (
	"context"
	"errors"

	alsv1 "github.com/lgc202/ingate/internal/pkg/rpc/gen/als/v1"
)

// Sink 定义访问日志批写入接缝（生命周期由组合根管理，不暴露 Close）。
// batchID 由上游批处理器/WAL 确定性生成，供 ClickHouse insert_deduplication_token 等幂等去重使用。
// 具体输出实现位于子包：stdout、clickhouse、kafka。
type Sink interface {
	WriteBatch(ctx context.Context, batchID string, events []*alsv1.AccessEvent) error
}

// NoopSink 丢弃全部日志，供关闭分析日志的单机极简模式与测试使用。
type NoopSink struct{}

// WriteBatch 空实现，直接返回 nil。
func (NoopSink) WriteBatch(context.Context, string, []*alsv1.AccessEvent) error {
	return nil
}

// MultiSink 将同一批日志扇出到多个下游 Sink，并汇总全部写入错误。
type MultiSink struct {
	sinks []Sink
}

// NewMultiSink 构造多目标扇出 Sink，自动忽略 nil 项。
func NewMultiSink(sinks ...Sink) *MultiSink {
	active := make([]Sink, 0, len(sinks))
	for _, sink := range sinks {
		if sink != nil {
			active = append(active, sink)
		}
	}

	return &MultiSink{sinks: active}
}

// WriteBatch 依次将同一批次与确定性 batchID 写入全部下游 Sink。
func (m *MultiSink) WriteBatch(ctx context.Context, batchID string, events []*alsv1.AccessEvent) error {
	if len(m.sinks) == 0 || len(events) == 0 {
		return nil
	}

	var errs []error
	for _, sink := range m.sinks {
		if err := sink.WriteBatch(ctx, batchID, events); err != nil {
			errs = append(errs, err)
		}
	}

	return errors.Join(errs...)
}
