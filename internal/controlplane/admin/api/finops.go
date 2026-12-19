package api

import "time"

// ModelPricing 描述对外返回的扁平模型定价条目资源。
type ModelPricing struct {
	Namespace                   string     `json:"namespace"`
	Name                        string     `json:"name"`
	DisplayName                 string     `json:"displayName"`
	Provider                    string     `json:"provider"`
	Model                       string     `json:"model"`
	InputPerMillionMicros       int64      `json:"inputPerMillionMicros"`
	CachedInputPerMillionMicros int64      `json:"cachedInputPerMillionMicros"`
	OutputPerMillionMicros      int64      `json:"outputPerMillionMicros"`
	Currency                    string     `json:"currency,omitempty"`
	Version                     int64      `json:"version"`
	CreatedAt                   *time.Time `json:"createdAt"`
	UpdatedAt                   *time.Time `json:"updatedAt,omitempty"`
}

// CreateModelPricingRequest 定义创建模型定价条目的请求体。
type CreateModelPricingRequest struct {
	Name                        string `json:"name,omitempty"`
	DisplayName                 string `json:"displayName"`
	Provider                    string `json:"provider" binding:"required"`
	Model                       string `json:"model" binding:"required"`
	InputPerMillionMicros       int64  `json:"inputPerMillionMicros"`
	CachedInputPerMillionMicros int64  `json:"cachedInputPerMillionMicros"`
	OutputPerMillionMicros      int64  `json:"outputPerMillionMicros"`
	Currency                    string `json:"currency,omitempty"`
}

// UpdateModelPricingRequest 定义按乐观锁版本更新模型定价条目的请求体。
type UpdateModelPricingRequest struct {
	Version                     int64  `json:"version" binding:"required,min=1"`
	DisplayName                 string `json:"displayName"`
	Provider                    string `json:"provider" binding:"required"`
	Model                       string `json:"model" binding:"required"`
	InputPerMillionMicros       int64  `json:"inputPerMillionMicros"`
	CachedInputPerMillionMicros int64  `json:"cachedInputPerMillionMicros"`
	OutputPerMillionMicros      int64  `json:"outputPerMillionMicros"`
	Currency                    string `json:"currency,omitempty"`
}

// BudgetPolicy 描述对外返回的扁平 FinOps 月度预算策略资源。
type BudgetPolicy struct {
	Namespace          string     `json:"namespace"`
	Name               string     `json:"name"`
	DisplayName        string     `json:"displayName"`
	Consumer           string     `json:"consumer"`
	MonthlyLimitMicros int64      `json:"monthlyLimitMicros"`
	HardLimit          bool       `json:"hardLimit"`
	AlertThresholdPct  int32      `json:"alertThresholdPct,omitempty"`
	Enabled            bool       `json:"enabled"`
	Version            int64      `json:"version"`
	CreatedAt          *time.Time `json:"createdAt"`
	UpdatedAt          *time.Time `json:"updatedAt,omitempty"`
}

// CreateBudgetPolicyRequest 定义创建 FinOps 预算策略的请求体。
type CreateBudgetPolicyRequest struct {
	Name               string `json:"name,omitempty"`
	DisplayName        string `json:"displayName"`
	Consumer           string `json:"consumer" binding:"required"`
	MonthlyLimitMicros int64  `json:"monthlyLimitMicros" binding:"required,min=1"`
	HardLimit          bool   `json:"hardLimit"`
	AlertThresholdPct  int32  `json:"alertThresholdPct,omitempty"`
	Enabled            bool   `json:"enabled"`
}

// UpdateBudgetPolicyRequest 定义按乐观锁版本更新 FinOps 预算策略的请求体。
type UpdateBudgetPolicyRequest struct {
	Version            int64  `json:"version" binding:"required,min=1"`
	DisplayName        string `json:"displayName"`
	Consumer           string `json:"consumer" binding:"required"`
	MonthlyLimitMicros int64  `json:"monthlyLimitMicros" binding:"required,min=1"`
	HardLimit          bool   `json:"hardLimit"`
	AlertThresholdPct  int32  `json:"alertThresholdPct,omitempty"`
	Enabled            bool   `json:"enabled"`
}

// BudgetSpendItem 描述单个调用方在自然月内的累计支出账本条目。
type BudgetSpendItem struct {
	Consumer    string     `json:"consumer"`
	PeriodYM    string     `json:"periodYm"`
	SpentMicros int64      `json:"spentMicros"`
	Alerted     bool       `json:"alerted"`
	UpdatedAt   *time.Time `json:"updatedAt,omitempty"`
}

// ListBudgetSpendResponse 定义月度费用账本汇总响应体。
type ListBudgetSpendResponse struct {
	PeriodYM string            `json:"periodYm"`
	Items    []BudgetSpendItem `json:"items"`
}
