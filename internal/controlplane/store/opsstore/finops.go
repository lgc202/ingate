package opsstore

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/lgc202/ingate/internal/pkg/gateway"
)

// BudgetLedger 记录单个调用方在自然月（YYYY-MM）内的 FinOps 费用累计账本。
type BudgetLedger struct {
	Cluster      string
	Namespace    string
	ConsumerName string
	PeriodYM     string
	SpentMicros  int64
	Alerted      bool
	UpdatedAt    time.Time
}

// AddBudgetSpend 原子累加指定调用方在目标月份的微美元支出。
func (s *Store) AddBudgetSpend(ctx context.Context, cluster, namespace, consumerName, periodYM string, deltaMicros int64, alerted bool) (BudgetLedger, error) {
	cluster = gateway.NormalizeCluster(cluster)
	ns := normalizeNamespace(namespace)

	var l BudgetLedger
	err := s.pool.QueryRow(ctx, `
		INSERT INTO budget_ledgers (cluster, namespace, consumer_name, period_ym, spent_micros, alerted, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, now())
		ON CONFLICT (cluster, namespace, consumer_name, period_ym) DO UPDATE SET
			spent_micros = budget_ledgers.spent_micros + EXCLUDED.spent_micros,
			alerted = budget_ledgers.alerted OR EXCLUDED.alerted,
			updated_at = now()
		RETURNING cluster, namespace, consumer_name, period_ym, spent_micros, alerted, updated_at
	`, cluster, ns, consumerName, periodYM, deltaMicros, alerted).Scan(
		&l.Cluster, &l.Namespace, &l.ConsumerName, &l.PeriodYM, &l.SpentMicros, &l.Alerted, &l.UpdatedAt,
	)
	if err != nil {
		return BudgetLedger{}, fmt.Errorf("add budget spend: %w", err)
	}

	return l, nil
}

// GetBudgetSpend 读取指定调用方在目标月份的费用累计账本。
func (s *Store) GetBudgetSpend(ctx context.Context, cluster, namespace, consumerName, periodYM string) (BudgetLedger, error) {
	cluster = gateway.NormalizeCluster(cluster)
	ns := normalizeNamespace(namespace)

	var l BudgetLedger
	err := s.pool.QueryRow(ctx, `
		SELECT cluster, namespace, consumer_name, period_ym, spent_micros, alerted, updated_at
		FROM budget_ledgers
		WHERE cluster = $1 AND namespace = $2 AND consumer_name = $3 AND period_ym = $4
	`, cluster, ns, consumerName, periodYM).Scan(
		&l.Cluster, &l.Namespace, &l.ConsumerName, &l.PeriodYM, &l.SpentMicros, &l.Alerted, &l.UpdatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return BudgetLedger{
			Cluster:      cluster,
			Namespace:    ns,
			ConsumerName: consumerName,
			PeriodYM:     periodYM,
		}, nil
	}

	if err != nil {
		return BudgetLedger{}, fmt.Errorf("get budget spend: %w", err)
	}

	return l, nil
}

// ListBudgetLedgers 列出指定命名空间与月份下所有调用方的费用账本。
func (s *Store) ListBudgetLedgers(ctx context.Context, cluster, namespace, periodYM string) ([]BudgetLedger, error) {
	cluster = gateway.NormalizeCluster(cluster)
	ns := normalizeNamespace(namespace)

	rows, err := s.pool.Query(ctx, `
		SELECT cluster, namespace, consumer_name, period_ym, spent_micros, alerted, updated_at
		FROM budget_ledgers
		WHERE cluster = $1 AND namespace = $2 AND period_ym = $3
		ORDER BY spent_micros DESC, consumer_name ASC
	`, cluster, ns, periodYM)
	if err != nil {
		return nil, fmt.Errorf("list budget ledgers: %w", err)
	}

	defer rows.Close()

	var items []BudgetLedger
	for rows.Next() {
		var l BudgetLedger
		if err := rows.Scan(
			&l.Cluster, &l.Namespace, &l.ConsumerName, &l.PeriodYM, &l.SpentMicros, &l.Alerted, &l.UpdatedAt,
		); err != nil {
			return nil, fmt.Errorf("scan budget ledger: %w", err)
		}

		items = append(items, l)
	}

	return items, rows.Err()
}
