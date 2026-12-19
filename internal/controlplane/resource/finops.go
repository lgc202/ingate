package resource

import (
	"errors"
	"fmt"
	"strings"
)

// ModelPricing 声明单个模型按百万 Token 计价的微美元单价（1 USD = 1_000_000 micros）。
type ModelPricing struct {
	Meta                        ResourceMeta `json:"meta"`
	DisplayName                 string       `json:"displayName"`
	Provider                    string       `json:"provider"`
	Model                       string       `json:"model"`
	InputPerMillionMicros       int64        `json:"inputPerMillionMicros"`
	CachedInputPerMillionMicros int64        `json:"cachedInputPerMillionMicros"`
	OutputPerMillionMicros      int64        `json:"outputPerMillionMicros"`
	Currency                    string       `json:"currency,omitempty"`
}

// BudgetPolicy 声明按调用方生效的 FinOps 月度预算账本上限与硬阻断策略。
type BudgetPolicy struct {
	Meta               ResourceMeta `json:"meta"`
	DisplayName        string       `json:"displayName"`
	Consumer           string       `json:"consumer"`
	MonthlyLimitMicros int64        `json:"monthlyLimitMicros"`
	HardLimit          bool         `json:"hardLimit"`
	AlertThresholdPct  int32        `json:"alertThresholdPct,omitempty"`
	Enabled            bool         `json:"enabled"`
}

// SetDefaultsModelPricing 补齐默认计价币种（USD）。
func SetDefaultsModelPricing(p *ModelPricing) {
	if p != nil && p.Currency == "" {
		p.Currency = "USD"
	}
}

// SetDefaultsBudgetPolicy 补齐默认告警阈值（80%）。
func SetDefaultsBudgetPolicy(b *BudgetPolicy) {
	if b != nil && b.AlertThresholdPct == 0 {
		b.AlertThresholdPct = 80
	}
}

// ValidateModelPricing 校验模型定价表的静态不变量。
func ValidateModelPricing(p *ModelPricing) error {
	if p == nil {
		return errors.New("model pricing is required")
	}

	if err := ValidateDNS1123Label(p.Meta.Namespace); err != nil {
		return fmt.Errorf("model pricing namespace: %w", err)
	}

	if err := ValidateDNS1123Label(p.Meta.Name); err != nil {
		return fmt.Errorf("model pricing name: %w", err)
	}

	if strings.TrimSpace(p.Provider) == "" {
		return errors.New("model pricing provider is required")
	}

	if strings.TrimSpace(p.Model) == "" {
		return errors.New("model pricing model is required")
	}

	if p.InputPerMillionMicros < 0 || p.CachedInputPerMillionMicros < 0 || p.OutputPerMillionMicros < 0 {
		return errors.New("model pricing rates must not be negative")
	}

	return nil
}

// ValidateBudgetPolicy 校验 FinOps 预算策略的静态不变量。
func ValidateBudgetPolicy(b *BudgetPolicy) error {
	if b == nil {
		return errors.New("budget policy is required")
	}

	if err := ValidateDNS1123Label(b.Meta.Namespace); err != nil {
		return fmt.Errorf("budget policy namespace: %w", err)
	}

	if err := ValidateDNS1123Label(b.Meta.Name); err != nil {
		return fmt.Errorf("budget policy name: %w", err)
	}

	if err := ValidateDNS1123Label(b.Consumer); err != nil {
		return fmt.Errorf("budget policy consumer: %w", err)
	}

	if b.MonthlyLimitMicros <= 0 {
		return errors.New("budget policy monthlyLimitMicros must be positive")
	}

	if b.AlertThresholdPct < 0 || b.AlertThresholdPct > 100 {
		return errors.New("budget policy alertThresholdPct must be between 0 and 100")
	}

	return nil
}
