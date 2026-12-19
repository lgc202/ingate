package policy

import (
	"testing"
	"time"

	"github.com/lgc202/ingate/internal/dataplane/snapshot"
)

func TestBudgetTrackerEnforcementAndAlerting(t *testing.T) {
	tracker := NewBudgetTracker()
	now := time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC)

	pricing := snapshot.ModelPricing{
		Namespace:                   "prod",
		Provider:                    "openai",
		Model:                       "gpt-4o",
		InputPerMillionMicros:       2_500_000,
		CachedInputPerMillionMicros: 1_250_000,
		OutputPerMillionMicros:      10_000_000,
	}
	budget := snapshot.BudgetPolicy{
		Namespace:          "prod",
		Name:               "team-a-budget",
		ConsumerName:       "team-a",
		MonthlyLimitMicros: 100_000,
		HardLimit:          true,
		AlertThresholdPct:  80,
		Enabled:            true,
	}

	// 初始允许且未触发告警。
	d0 := tracker.CheckBudget("prod", "team-a", budget, now)
	if !d0.Allowed || d0.AlertTriggered {
		t.Fatalf("initial CheckBudget = %+v, want allowed without alert", d0)
	}

	// 消费 85,000 micros（85%）：允许但触发告警。
	cost1 := tracker.RecordUsage("prod", "team-a", pricing, 2_000, 0, 8_000, now)
	if cost1 != 85_000 {
		t.Fatalf("cost1 = %d, want 85000", cost1)
	}

	d1 := tracker.CheckBudget("prod", "team-a", budget, now)
	if !d1.Allowed || !d1.AlertTriggered {
		t.Fatalf("at 85%% CheckBudget = %+v, want allowed=true alert=true", d1)
	}

	// 再消费缓存输入 4,000（5,000 micros）+ 输出 2,000（20,000 micros），总计 110,000 >= 100,000：触发硬阻断。
	cost2 := tracker.RecordUsage("prod", "team-a", pricing, 0, 4_000, 2_000, now)
	if cost2 != 25_000 {
		t.Fatalf("cost2 = %d, want 25000", cost2)
	}

	d2 := tracker.CheckBudget("prod", "team-a", budget, now)
	if d2.Allowed || !d2.AlertTriggered {
		t.Fatalf("over limit CheckBudget = %+v, want allowed=false alert=true", d2)
	}

	// 跨月自动开启新自然月账本。
	nextMonth := now.AddDate(0, 1, 0)
	d3 := tracker.CheckBudget("prod", "team-a", budget, nextMonth)
	if !d3.Allowed || d3.SpentMicros != 0 {
		t.Fatalf("next month CheckBudget = %+v, want allowed with 0 spent", d3)
	}
}
