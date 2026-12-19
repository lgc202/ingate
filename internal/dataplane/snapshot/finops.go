package snapshot

import (
	"strings"

	aidataplanev1 "github.com/lgc202/ingate/internal/pkg/rpc/gen/aidataplane/v1"
)

// ModelPricing 是编译到数据面快照的只读模型微美元单价条目。
type ModelPricing struct {
	Namespace                   string
	Provider                    string
	Model                       string
	InputPerMillionMicros       int64
	CachedInputPerMillionMicros int64
	OutputPerMillionMicros      int64
	Currency                    string
}

// BudgetPolicy 是编译到数据面快照的只读调用方 FinOps 月度预算策略。
type BudgetPolicy struct {
	Namespace          string
	Name               string
	ConsumerName       string
	ConsumerUID        string
	MonthlyLimitMicros int64
	HardLimit          bool
	AlertThresholdPct  int32
	Enabled            bool
}

type modelPricingKey struct {
	namespace string
	provider  string
	model     string
}

type budgetPolicyKey struct {
	namespace    string
	consumerName string
}

// LookupModelPricing 按命名空间、上游提供商与模型名查找模型定价（缺失 provider 时回退到通配 provider）。
func (s *Snapshot) LookupModelPricing(namespace, provider, model string) (ModelPricing, bool) {
	if s == nil || len(s.modelPricings) == 0 || model == "" {
		return ModelPricing{}, false
	}

	lp := strings.ToLower(strings.TrimSpace(provider))
	lm := strings.ToLower(strings.TrimSpace(model))
	if p, ok := s.modelPricings[modelPricingKey{namespace: namespace, provider: lp, model: lm}]; ok {
		return p, true
	}

	if p, ok := s.modelPricings[modelPricingKey{namespace: namespace, provider: "*", model: lm}]; ok {
		return p, true
	}

	return ModelPricing{}, false
}

// LookupBudgetPolicy 按命名空间与调用方名称查找启用的 FinOps 月度预算策略。
func (s *Snapshot) LookupBudgetPolicy(namespace, consumerName string) (BudgetPolicy, bool) {
	if s == nil || len(s.budgetPolicies) == 0 || consumerName == "" {
		return BudgetPolicy{}, false
	}

	p, ok := s.budgetPolicies[budgetPolicyKey{namespace: namespace, consumerName: consumerName}]
	if !ok || !p.Enabled {
		return BudgetPolicy{}, false
	}

	return p, true
}

func addModelPricing(dst map[modelPricingKey]ModelPricing, pb *aidataplanev1.ModelPricing) {
	if pb == nil || pb.GetModel() == "" {
		return
	}

	provider := strings.ToLower(strings.TrimSpace(pb.GetProvider()))
	if provider == "" {
		provider = "*"
	}

	model := strings.ToLower(strings.TrimSpace(pb.GetModel()))
	dst[modelPricingKey{namespace: pb.GetNamespace(), provider: provider, model: model}] = ModelPricing{
		Namespace:                   pb.GetNamespace(),
		Provider:                    provider,
		Model:                       model,
		InputPerMillionMicros:       pb.GetInputPerMillionMicros(),
		CachedInputPerMillionMicros: pb.GetCachedInputPerMillionMicros(),
		OutputPerMillionMicros:      pb.GetOutputPerMillionMicros(),
		Currency:                    pb.GetCurrency(),
	}
}

func addBudgetPolicy(dst map[budgetPolicyKey]BudgetPolicy, pb *aidataplanev1.BudgetPolicy) {
	if pb == nil || !pb.GetEnabled() || pb.GetConsumerName() == "" {
		return
	}

	dst[budgetPolicyKey{namespace: pb.GetNamespace(), consumerName: pb.GetConsumerName()}] = BudgetPolicy{
		Namespace:          pb.GetNamespace(),
		Name:               pb.GetName(),
		ConsumerName:       pb.GetConsumerName(),
		ConsumerUID:        pb.GetConsumerUid(),
		MonthlyLimitMicros: pb.GetMonthlyLimitMicros(),
		HardLimit:          pb.GetHardLimit(),
		AlertThresholdPct:  pb.GetAlertThresholdPct(),
		Enabled:            pb.GetEnabled(),
	}
}
