package service

import (
	"context"
	"fmt"

	"github.com/lgc202/ingate/internal/controlplane/resource"
	"github.com/lgc202/ingate/internal/controlplane/store/configstore"
)

// ResourceStore 定义通用命名空间资源的存储契约。
type ResourceStore[T any] interface {
	Create(ctx context.Context, namespace, name string, obj T) (T, error)
	Get(ctx context.Context, namespace, name string) (T, error)
	List(ctx context.Context, params ListParams) (Page[T], error)
	Update(ctx context.Context, namespace, name string, version int64, obj T) (T, error)
	Delete(ctx context.Context, namespace, name string) error
}

// CRUD 封装命名空间声明式资源的通用创建、分页查询、更新与删除逻辑，并将存储错误映射为对外错误。
type CRUD[T any] struct {
	store    ResourceStore[T]
	resource Resource
}

// NewCRUD 创建通用资源业务服务；resource 同时用于生成资源 ID 前缀与错误元数据标识。
func NewCRUD[T any](store ResourceStore[T], resource Resource) *CRUD[T] {
	return &CRUD[T]{store: store, resource: resource}
}

// Create 使用可选显式名称或服务端生成标识持久化资源。
func (c *CRUD[T]) Create(ctx context.Context, namespace, explicitName string, obj T) (T, error) {
	var zero T
	name, err := resolveResourceName(explicitName, c.resource)
	if err != nil {
		return zero, mapStoreError(err, c.resource)
	}

	item, err := c.store.Create(ctx, namespace, name, obj)

	return item, mapStoreError(err, c.resource)
}

// Get 读取单个资源。
func (c *CRUD[T]) Get(ctx context.Context, namespace, name string) (T, error) {
	item, err := c.store.Get(ctx, namespace, name)

	return item, mapStoreError(err, c.resource)
}

// List 补齐默认分页条件并列出资源。
func (c *CRUD[T]) List(ctx context.Context, params ListParams) (Page[T], error) {
	page, err := c.store.List(ctx, params.WithDefaultPagination())

	return page, mapStoreError(err, c.resource)
}

// Update 按乐观锁版本号完整替换资源。
func (c *CRUD[T]) Update(ctx context.Context, namespace, name string, version int64, obj T) (T, error) {
	var zero T
	if version <= 0 {
		return zero, mapStoreError(fmt.Errorf("%w: version must be positive", errInvalidSpec), c.resource)
	}

	item, err := c.store.Update(ctx, namespace, name, version, obj)

	return item, mapStoreError(err, c.resource)
}

// Delete 删除指定资源。
func (c *CRUD[T]) Delete(ctx context.Context, namespace, name string) error {
	return mapStoreError(c.store.Delete(ctx, namespace, name), c.resource)
}

type configStoreAdapter[T any] struct {
	cluster  string
	readOnly bool
	setMeta  func(*T, resource.ResourceMeta)
	prepare  func(*T) error
	createFn func(context.Context, T) (T, error)
	getFn    func(context.Context, string, string, string) (T, error)
	listFn   func(context.Context, string, configstore.ListParams) ([]T, int64, error)
	updateFn func(context.Context, T) (T, error)
	deleteFn func(context.Context, string, string, string) error
}

func (a *configStoreAdapter[T]) Create(ctx context.Context, namespace, name string, obj T) (T, error) {
	var zero T
	if a.readOnly {
		return zero, errReadOnly
	}

	a.setMeta(&obj, resource.ResourceMeta{Cluster: a.cluster, Namespace: namespace, Name: name})
	if err := a.prepare(&obj); err != nil {
		return zero, fmt.Errorf("%w: %w", errInvalidSpec, err)
	}

	return a.createFn(ctx, obj)
}

func (a *configStoreAdapter[T]) Get(ctx context.Context, namespace, name string) (T, error) {
	return a.getFn(ctx, a.cluster, namespace, name)
}

func (a *configStoreAdapter[T]) List(ctx context.Context, params ListParams) (Page[T], error) {
	rows, total, err := a.listFn(ctx, params.Namespace, configstore.ListParams{
		Cluster:  a.cluster,
		Query:    params.Query,
		Page:     params.Page,
		PageSize: params.PageSize,
		Gateway:  params.Gateway,
		Backend:  params.Backend,
		Consumer: params.Consumer,
		Type:     params.Type,
	})
	if err != nil {
		return Page[T]{}, err
	}

	return Page[T]{
		Items:    rows,
		Total:    total,
		Page:     params.Page,
		PageSize: params.PageSize,
	}, nil
}

func (a *configStoreAdapter[T]) Update(ctx context.Context, namespace, name string, version int64, obj T) (T, error) {
	var zero T
	if a.readOnly {
		return zero, errReadOnly
	}

	a.setMeta(&obj, resource.ResourceMeta{Cluster: a.cluster, Namespace: namespace, Name: name, Version: version})
	if err := a.prepare(&obj); err != nil {
		return zero, fmt.Errorf("%w: %w", errInvalidSpec, err)
	}

	return a.updateFn(ctx, obj)
}

func (a *configStoreAdapter[T]) Delete(ctx context.Context, namespace, name string) error {
	if a.readOnly {
		return errReadOnly
	}

	return a.deleteFn(ctx, a.cluster, namespace, name)
}

func newGatewayAdapter(s *configstore.Store, cluster string, readOnly bool) ResourceStore[resource.Gateway] {
	return &configStoreAdapter[resource.Gateway]{
		cluster: cluster, readOnly: readOnly,
		setMeta:  func(g *resource.Gateway, m resource.ResourceMeta) { g.Meta = m },
		prepare:  resource.ValidateGateway,
		createFn: s.CreateGateway, getFn: s.GetGateway, listFn: s.ListGateways,
		updateFn: s.UpdateGateway, deleteFn: s.DeleteGateway,
	}
}

func newBackendAdapter(s *configstore.Store, cluster string, readOnly bool) ResourceStore[resource.Backend] {
	return &configStoreAdapter[resource.Backend]{
		cluster: cluster, readOnly: readOnly,
		setMeta: func(b *resource.Backend, m resource.ResourceMeta) { b.Meta = m },
		prepare: func(b *resource.Backend) error {
			resource.SetDefaultsBackend(b)
			return resource.ValidateBackend(b)
		},
		createFn: s.CreateBackend, getFn: s.GetBackend, listFn: s.ListBackends,
		updateFn: s.UpdateBackend, deleteFn: s.DeleteBackend,
	}
}

func newAIBackendAdapter(s *configstore.Store, cluster string, readOnly bool) ResourceStore[resource.AIBackend] {
	return &configStoreAdapter[resource.AIBackend]{
		cluster: cluster, readOnly: readOnly,
		setMeta: func(b *resource.AIBackend, m resource.ResourceMeta) { b.Meta = m },
		prepare: func(b *resource.AIBackend) error {
			resource.SetDefaultsAIBackend(b)
			return resource.ValidateAIBackend(b)
		},
		createFn: s.CreateAIBackend, getFn: s.GetAIBackend, listFn: s.ListAIBackends,
		updateFn: s.UpdateAIBackend, deleteFn: s.DeleteAIBackend,
	}
}

func newMCPBackendAdapter(s *configstore.Store, cluster string, readOnly bool) ResourceStore[resource.MCPBackend] {
	return &configStoreAdapter[resource.MCPBackend]{
		cluster: cluster, readOnly: readOnly,
		setMeta: func(b *resource.MCPBackend, m resource.ResourceMeta) { b.Meta = m },
		prepare: func(b *resource.MCPBackend) error {
			resource.SetDefaultsMCPBackend(b)
			return resource.ValidateMCPBackend(b)
		},
		createFn: s.CreateMCPBackend, getFn: s.GetMCPBackend, listFn: s.ListMCPBackends,
		updateFn: s.UpdateMCPBackend, deleteFn: s.DeleteMCPBackend,
	}
}

func newHTTPRouteAdapter(s *configstore.Store, cluster string, readOnly bool) ResourceStore[resource.HTTPRoute] {
	return &configStoreAdapter[resource.HTTPRoute]{
		cluster: cluster, readOnly: readOnly,
		setMeta: func(r *resource.HTTPRoute, m resource.ResourceMeta) { r.Meta = m },
		prepare: func(r *resource.HTTPRoute) error {
			resource.SetDefaultsHTTPRoute(r)
			return resource.ValidateHTTPRoute(r)
		},
		createFn: s.CreateHTTPRoute, getFn: s.GetHTTPRoute, listFn: s.ListHTTPRoutes,
		updateFn: s.UpdateHTTPRoute, deleteFn: s.DeleteHTTPRoute,
	}
}

func newModelRouteAdapter(s *configstore.Store, cluster string, readOnly bool) ResourceStore[resource.ModelRoute] {
	return &configStoreAdapter[resource.ModelRoute]{
		cluster: cluster, readOnly: readOnly,
		setMeta: func(r *resource.ModelRoute, m resource.ResourceMeta) { r.Meta = m },
		prepare: func(r *resource.ModelRoute) error {
			resource.SetDefaultsModelRoute(r)
			return resource.ValidateModelRoute(r)
		},
		createFn: s.CreateModelRoute, getFn: s.GetModelRoute, listFn: s.ListModelRoutes,
		updateFn: s.UpdateModelRoute, deleteFn: s.DeleteModelRoute,
	}
}

func newMCPRouteAdapter(s *configstore.Store, cluster string, readOnly bool) ResourceStore[resource.MCPRoute] {
	return &configStoreAdapter[resource.MCPRoute]{
		cluster: cluster, readOnly: readOnly,
		setMeta: func(r *resource.MCPRoute, m resource.ResourceMeta) { r.Meta = m },
		prepare: func(r *resource.MCPRoute) error {
			resource.SetDefaultsMCPRoute(r)
			return resource.ValidateMCPRoute(r)
		},
		createFn: s.CreateMCPRoute, getFn: s.GetMCPRoute, listFn: s.ListMCPRoutes,
		updateFn: s.UpdateMCPRoute, deleteFn: s.DeleteMCPRoute,
	}
}

func newConsumerAdapter(s *configstore.Store, cluster string, readOnly bool) ResourceStore[resource.Consumer] {
	return &configStoreAdapter[resource.Consumer]{
		cluster: cluster, readOnly: readOnly,
		setMeta: func(c *resource.Consumer, m resource.ResourceMeta) { c.Meta = m },
		prepare: func(c *resource.Consumer) error {
			resource.SetDefaultsConsumer(c)
			return resource.ValidateConsumer(c)
		},
		createFn: s.CreateConsumer, getFn: s.GetConsumer, listFn: s.ListConsumers,
		updateFn: s.UpdateConsumer, deleteFn: s.DeleteConsumer,
	}
}

func newAccountRuleAdapter(s *configstore.Store, cluster string, readOnly bool) ResourceStore[resource.AccountRule] {
	return &configStoreAdapter[resource.AccountRule]{
		cluster: cluster, readOnly: readOnly,
		setMeta: func(r *resource.AccountRule, m resource.ResourceMeta) { r.Meta = m },
		prepare: func(r *resource.AccountRule) error {
			resource.SetDefaultsAccountRule(r)
			return resource.ValidateAccountRule(r)
		},
		createFn: s.CreateAccountRule, getFn: s.GetAccountRule, listFn: s.ListAccountRules,
		updateFn: s.UpdateAccountRule, deleteFn: s.DeleteAccountRule,
	}
}

func newModelPricingAdapter(s *configstore.Store, cluster string, readOnly bool) ResourceStore[resource.ModelPricing] {
	return &configStoreAdapter[resource.ModelPricing]{
		cluster: cluster, readOnly: readOnly,
		setMeta: func(p *resource.ModelPricing, m resource.ResourceMeta) { p.Meta = m },
		prepare: func(p *resource.ModelPricing) error {
			resource.SetDefaultsModelPricing(p)
			return resource.ValidateModelPricing(p)
		},
		createFn: s.CreateModelPricing, getFn: s.GetModelPricing, listFn: s.ListModelPricings,
		updateFn: s.UpdateModelPricing, deleteFn: s.DeleteModelPricing,
	}
}

func newBudgetPolicyAdapter(s *configstore.Store, cluster string, readOnly bool) ResourceStore[resource.BudgetPolicy] {
	return &configStoreAdapter[resource.BudgetPolicy]{
		cluster: cluster, readOnly: readOnly,
		setMeta: func(b *resource.BudgetPolicy, m resource.ResourceMeta) { b.Meta = m },
		prepare: func(b *resource.BudgetPolicy) error {
			resource.SetDefaultsBudgetPolicy(b)
			return resource.ValidateBudgetPolicy(b)
		},
		createFn: s.CreateBudgetPolicy, getFn: s.GetBudgetPolicy, listFn: s.ListBudgetPolicies,
		updateFn: s.UpdateBudgetPolicy, deleteFn: s.DeleteBudgetPolicy,
	}
}
