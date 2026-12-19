// Package clickhouse 提供基于 ClickHouse 同步批量写入与块级去重令牌的访问日志 Sink。
package clickhouse

import (
	"context"

	"github.com/ClickHouse/clickhouse-go/v2/lib/driver"

	"github.com/lgc202/ingate/internal/pkg/accesslog"
	chdb "github.com/lgc202/ingate/internal/pkg/db/clickhouse"
	alsv1 "github.com/lgc202/ingate/internal/pkg/rpc/gen/als/v1"
)

var _ accesslog.Sink = (*Sink)(nil)

// Sink 将访问日志批次同步写入 ClickHouse，并透传确定性 batchID 作为 insert_deduplication_token。
type Sink struct {
	conn driver.Conn
}

// New 构造 ClickHouse 访问日志写入 Sink。
func New(conn driver.Conn) *Sink {
	return &Sink{conn: conn}
}

// WriteBatch 同步写入整批事件。
func (s *Sink) WriteBatch(ctx context.Context, batchID string, events []*alsv1.AccessEvent) error {
	return chdb.WriteEventsWithToken(ctx, s.conn, batchID, events)
}
