package service

import (
	"context"
	"strings"
	"time"

	"github.com/lgc202/ingate/internal/controlplane/store/opsstore"
	"github.com/lgc202/ingate/internal/pkg/gateway"
)

// FinOps 提供 FinOps 月度预算账本查询服务。
type FinOps struct {
	ops     *opsstore.Store
	cluster string
}

// NewFinOps 构造 FinOps 费用账本查询服务。
func NewFinOps(ops *opsstore.Store, cluster string) *FinOps {
	return &FinOps{
		ops:     ops,
		cluster: gateway.NormalizeCluster(cluster),
	}
}

// ListBudgetLedgers 查询指定命名空间与月份（YYYY-MM，缺省为当月）的费用账本。
func (f *FinOps) ListBudgetLedgers(ctx context.Context, namespace, periodYM string) (string, []opsstore.BudgetLedger, error) {
	period := strings.TrimSpace(periodYM)
	if period == "" {
		period = time.Now().UTC().Format("2006-01")
	}

	if f.ops == nil {
		return period, nil, nil
	}

	items, err := f.ops.ListBudgetLedgers(ctx, f.cluster, namespace, period)
	if err != nil {
		return period, nil, mapStoreError(err, ResourceBudgetLedger)
	}

	return period, items, nil
}
