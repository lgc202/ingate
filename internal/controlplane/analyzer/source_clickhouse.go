package analyzer

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/lgc202/ingate/internal/pkg/accesslog"
)

const defaultClickHouseBatchLimit = 500

// Event 是分析器消费的标准单条访问事件，兼容 ClickHouse 微批与 Kafka 实时流两种来源。
type Event struct {
	Cluster    string
	Namespace  string
	Host       string
	Method     string
	Path       string
	StatusCode uint32
	Principal  string
	OccurredAt time.Time
}

// EventSource 抽象异步分析器的微批事件拉取来源（ClickHouse 游标或 Kafka 消费组）。
type EventSource interface {
	Fetch(ctx context.Context) ([]Event, error)
}

// RecordLister 抽象只读访问日志查询能力，避免 analyzer 直接耦合存储实现。
type RecordLister func(ctx context.Context, query accesslog.Query) ([]accesslog.Record, error)

// ClickHouseSource 基于时间游标增量拉取 ClickHouse 访问日志明细，供单机或未部署 Kafka 场景使用。
type ClickHouseSource struct {
	cluster    string
	namespaces []string
	lister     RecordLister
	batchLimit int

	mu     sync.Mutex
	cursor map[string]time.Time
}

// NewClickHouseSource 创建基于时间游标的 ClickHouse 微批拉取源。
func NewClickHouseSource(cluster string, namespaces []string, lister RecordLister) *ClickHouseSource {
	nsList := namespaces
	if len(nsList) == 0 {
		nsList = []string{"default"}
	}

	return &ClickHouseSource{
		cluster:    cluster,
		namespaces: nsList,
		lister:     lister,
		batchLimit: defaultClickHouseBatchLimit,
		cursor:     make(map[string]time.Time, len(nsList)),
	}
}

// Fetch 按各命名空间游标拉取增量访问日志并推进游标。
func (s *ClickHouseSource) Fetch(ctx context.Context) ([]Event, error) {
	if s.lister == nil {
		return nil, nil
	}

	now := time.Now().UTC()
	var events []Event

	for _, ns := range s.namespaces {
		since := s.getCursor(ns, now.Add(-5*time.Minute))
		records, err := s.lister(ctx, accesslog.Query{
			Namespace: ns,
			StartTime: since,
			EndTime:   now,
			Limit:     s.batchLimit,
		})
		if err != nil {
			return nil, fmt.Errorf("fetch clickhouse records for namespace %q: %w", ns, err)
		}

		maxTime := since
		for _, rec := range records {
			evTime := rec.Entry.StartTime.UTC()
			if evTime.After(maxTime) {
				maxTime = evTime
			}

			principal := ""
			if rec.Model != nil && rec.Model.ConsumerName != "" {
				principal = rec.Model.ConsumerName
			} else if rec.MCP != nil && rec.MCP.ConsumerName != "" {
				principal = rec.MCP.ConsumerName
			}

			host := rec.Entry.RouteName
			if host == "" {
				host = rec.Entry.UpstreamCluster
			}

			events = append(events, Event{
				Cluster:    s.cluster,
				Namespace:  ns,
				Host:       host,
				Method:     rec.Entry.Method,
				Path:       rec.Entry.Path,
				StatusCode: rec.Entry.StatusCode,
				Principal:  principal,
				OccurredAt: evTime,
			})
		}

		if len(records) > 0 {
			s.setCursor(ns, maxTime.Add(time.Millisecond))
		}
	}

	return events, nil
}

func (s *ClickHouseSource) getCursor(ns string, fallback time.Time) time.Time {
	s.mu.Lock()
	defer s.mu.Unlock()

	if ts, ok := s.cursor[ns]; ok && !ts.IsZero() {
		return ts
	}

	return fallback
}

func (s *ClickHouseSource) setCursor(ns string, ts time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.cursor[ns] = ts
}
