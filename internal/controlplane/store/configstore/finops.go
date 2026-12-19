package configstore

import (
	"context"

	"github.com/jackc/pgx/v5"

	"github.com/lgc202/ingate/internal/controlplane/resource"
)

// CreateModelPricing 创建模型定价条目。
func (s *Store) CreateModelPricing(ctx context.Context, p resource.ModelPricing) (resource.ModelPricing, error) {
	meta, err := createSpecRow(ctx, s, tableModelPricings, p.Meta, p.DisplayName, p)
	if err != nil {
		return resource.ModelPricing{}, err
	}

	p.Meta = meta

	return p, nil
}

// GetModelPricing 读取单个模型定价条目。
func (s *Store) GetModelPricing(ctx context.Context, cluster, namespace, name string) (resource.ModelPricing, error) {
	meta, item, err := getSpecRow[resource.ModelPricing](ctx, s, tableModelPricings, cluster, namespace, name)
	if err != nil {
		return resource.ModelPricing{}, err
	}

	item.Meta = meta

	return item, nil
}

// ListModelPricings 分页列出命名空间下的模型定价表。
func (s *Store) ListModelPricings(ctx context.Context, namespace string, params ListParams) ([]resource.ModelPricing, int64, error) {
	rows, total, err := listSpecRows[resource.ModelPricing](ctx, s, tableModelPricings, namespace, params, nil, nil, "")
	if err != nil {
		return nil, 0, err
	}

	items := make([]resource.ModelPricing, len(rows))
	for i, r := range rows {
		r.body.Meta = r.meta
		items[i] = r.body
	}

	return items, total, nil
}

// UpdateModelPricing 按乐观锁版本更新模型定价条目。
func (s *Store) UpdateModelPricing(ctx context.Context, p resource.ModelPricing) (resource.ModelPricing, error) {
	meta, err := updateSpecRow(ctx, s, tableModelPricings, p.Meta, p.DisplayName, p)
	if err != nil {
		return resource.ModelPricing{}, err
	}

	p.Meta = meta

	return p, nil
}

// DeleteModelPricing 删除模型定价条目。
func (s *Store) DeleteModelPricing(ctx context.Context, cluster, namespace, name string) error {
	return deleteSpecRow(ctx, s, tableModelPricings, cluster, namespace, name)
}

// CreateBudgetPolicy 创建 FinOps 预算策略。
func (s *Store) CreateBudgetPolicy(ctx context.Context, b resource.BudgetPolicy) (resource.BudgetPolicy, error) {
	meta, err := createSpecRow(ctx, s, tableBudgetPolicies, b.Meta, b.DisplayName, b)
	if err != nil {
		return resource.BudgetPolicy{}, err
	}

	b.Meta = meta

	return b, nil
}

// GetBudgetPolicy 读取单个 FinOps 预算策略。
func (s *Store) GetBudgetPolicy(ctx context.Context, cluster, namespace, name string) (resource.BudgetPolicy, error) {
	meta, item, err := getSpecRow[resource.BudgetPolicy](ctx, s, tableBudgetPolicies, cluster, namespace, name)
	if err != nil {
		return resource.BudgetPolicy{}, err
	}

	item.Meta = meta

	return item, nil
}

// ListBudgetPolicies 分页列出命名空间下的 FinOps 预算策略。
func (s *Store) ListBudgetPolicies(ctx context.Context, namespace string, params ListParams) ([]resource.BudgetPolicy, int64, error) {
	rows, total, err := listSpecRows[resource.BudgetPolicy](ctx, s, tableBudgetPolicies, namespace, params, nil, nil, "")
	if err != nil {
		return nil, 0, err
	}

	items := make([]resource.BudgetPolicy, len(rows))
	for i, r := range rows {
		r.body.Meta = r.meta
		items[i] = r.body
	}

	return items, total, nil
}

// UpdateBudgetPolicy 按乐观锁版本更新 FinOps 预算策略。
func (s *Store) UpdateBudgetPolicy(ctx context.Context, b resource.BudgetPolicy) (resource.BudgetPolicy, error) {
	meta, err := updateSpecRow(ctx, s, tableBudgetPolicies, b.Meta, b.DisplayName, b)
	if err != nil {
		return resource.BudgetPolicy{}, err
	}

	b.Meta = meta

	return b, nil
}

// DeleteBudgetPolicy 删除 FinOps 预算策略。
func (s *Store) DeleteBudgetPolicy(ctx context.Context, cluster, namespace, name string) error {
	return deleteSpecRow(ctx, s, tableBudgetPolicies, cluster, namespace, name)
}

func listAllModelPricingsTx(ctx context.Context, tx pgx.Tx, cluster string) ([]resource.ModelPricing, error) {
	rows, err := listAllSpecTx[resource.ModelPricing](ctx, tx, tableModelPricings, cluster)
	if err != nil {
		return nil, err
	}

	out := make([]resource.ModelPricing, len(rows))
	for i, r := range rows {
		r.body.Meta = r.meta
		out[i] = r.body
	}

	return out, nil
}

func listAllBudgetPoliciesTx(ctx context.Context, tx pgx.Tx, cluster string) ([]resource.BudgetPolicy, error) {
	rows, err := listAllSpecTx[resource.BudgetPolicy](ctx, tx, tableBudgetPolicies, cluster)
	if err != nil {
		return nil, err
	}

	out := make([]resource.BudgetPolicy, len(rows))
	for i, r := range rows {
		r.body.Meta = r.meta
		out[i] = r.body
	}

	return out, nil
}
