package policy

import (
	"sync"
	"time"

	"github.com/lgc202/ingate/internal/dataplane/snapshot"
	"github.com/lgc202/ingate/internal/pkg/gateway"
)

// BudgetDecision 描述单次请求在 FinOps 月度预算账本上的检查结论。
type BudgetDecision struct {
	Allowed        bool
	SpentMicros    int64
	LimitMicros    int64
	AlertTriggered bool
	PeriodYM       string
}

// BudgetSpendEntry 描述单个调用方在目标自然月内的累计费用快照。
type BudgetSpendEntry struct {
	Namespace    string
	ConsumerName string
	PeriodYM     string
	SpentMicros  int64
}

type budgetLedgerKey struct {
	namespace    string
	consumerName string
	periodYM     string
}

// BudgetTracker 维护按 (namespace, consumerName, YYYY-MM) 划分的 FinOps 月度微美元支出账本。
type BudgetTracker struct {
	mu      sync.RWMutex
	ledgers map[budgetLedgerKey]int64
}

// NewBudgetTracker 构造并发安全的 FinOps 月度预算账本追踪器。
func NewBudgetTracker() *BudgetTracker {
	return &BudgetTracker{
		ledgers: make(map[budgetLedgerKey]int64),
	}
}

// CheckBudget 根据调用方预算策略与当月累计支出判断是否允许继续推理及是否触发告警阈值。
func (t *BudgetTracker) CheckBudget(namespace, consumerName string, pol snapshot.BudgetPolicy, now time.Time) BudgetDecision {
	period := now.UTC().Format("2006-01")
	spent := t.MonthlySpend(namespace, consumerName, now)

	decision := BudgetDecision{
		Allowed:     true,
		SpentMicros: spent,
		LimitMicros: pol.MonthlyLimitMicros,
		PeriodYM:    period,
	}

	if !pol.Enabled || pol.MonthlyLimitMicros <= 0 {
		return decision
	}

	if pol.AlertThresholdPct > 0 && spent*100 >= pol.MonthlyLimitMicros*int64(pol.AlertThresholdPct) {
		decision.AlertTriggered = true
	}

	if pol.HardLimit && spent >= pol.MonthlyLimitMicros {
		decision.Allowed = false
	}

	return decision
}

// RecordUsage 根据模型定价表计算定点微美元费用并原子累加至当月预算账本，返回本次扣费金额。
func (t *BudgetTracker) RecordUsage(
	namespace, consumerName string,
	pricing snapshot.ModelPricing,
	inputTokens, cachedInputTokens, outputTokens int64,
	now time.Time,
) int64 {
	cost := gateway.EstimateCostMicros(
		pricing.InputPerMillionMicros,
		pricing.CachedInputPerMillionMicros,
		pricing.OutputPerMillionMicros,
		inputTokens,
		cachedInputTokens,
		outputTokens,
	)
	if cost <= 0 || consumerName == "" {
		return 0
	}

	key := budgetLedgerKey{
		namespace:    namespace,
		consumerName: consumerName,
		periodYM:     now.UTC().Format("2006-01"),
	}

	t.mu.Lock()
	t.ledgers[key] += cost
	t.mu.Unlock()

	return cost
}

// MonthlySpend 读取调用方在指定时间所在自然月的累计微美元费用。
func (t *BudgetTracker) MonthlySpend(namespace, consumerName string, now time.Time) int64 {
	key := budgetLedgerKey{
		namespace:    namespace,
		consumerName: consumerName,
		periodYM:     now.UTC().Format("2006-01"),
	}

	t.mu.RLock()
	defer t.mu.RUnlock()

	return t.ledgers[key]
}

// SnapshotPeriod 返回指定月份（YYYY-MM）所有调用方的费用快照副本。
func (t *BudgetTracker) SnapshotPeriod(periodYM string) []BudgetSpendEntry {
	t.mu.RLock()
	defer t.mu.RUnlock()

	var out []BudgetSpendEntry
	for k, spent := range t.ledgers {
		if k.periodYM != periodYM {
			continue
		}

		out = append(out, BudgetSpendEntry{
			Namespace:    k.namespace,
			ConsumerName: k.consumerName,
			PeriodYM:     k.periodYM,
			SpentMicros:  spent,
		})
	}

	return out
}
