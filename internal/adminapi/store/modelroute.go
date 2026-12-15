package store

import (
	"context"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/lgc202/ingate/internal/adminapi/types"
	"github.com/lgc202/ingate/internal/pkg/db/postgres"
	dbgen "github.com/lgc202/ingate/internal/pkg/db/postgres/gen"
	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
	gatewayclient "github.com/lgc202/ingate/pkg/generated/clientset/versioned/typed/gateway/v1alpha1"
)

// ModelRoute 负责 ModelRoute 资源的写入（API Server）与投影读取（PostgreSQL）。
type ModelRoute struct {
	client  gatewayclient.ModelRoutesGetter
	pool    postgres.Pool
	queries *dbgen.Queries
}

// NewModelRoute 创建 ModelRoute 存储门面。
func NewModelRoute(client gatewayclient.ModelRoutesGetter, pool postgres.Pool) *ModelRoute {
	return &ModelRoute{client: client, pool: pool, queries: newQueries(pool)}
}

// Create 在 API Server 创建 ModelRoute 并返回服务端保存后的状态。
func (r *ModelRoute) Create(ctx context.Context, namespace, name string, spec gatewayv1alpha1.ModelRouteSpec) (types.Resource[gatewayv1alpha1.ModelRouteSpec], error) {
	item := &gatewayv1alpha1.ModelRoute{
		ObjectMeta: metav1.ObjectMeta{Namespace: namespace, Name: name},
		Spec:       *spec.DeepCopy(),
	}

	return createResource(ctx, r.client.ModelRoutes(namespace), item, modelRouteSpec)
}

// Get 从 PostgreSQL 查询模型读取单个 ModelRoute。
func (r *ModelRoute) Get(ctx context.Context, namespace, name string) (types.Resource[gatewayv1alpha1.ModelRouteSpec], error) {
	row, err := r.queries.GetModelRoute(ctx, dbgen.GetModelRouteParams{Namespace: namespace, Name: name})
	if err != nil {
		return types.Resource[gatewayv1alpha1.ModelRouteSpec]{}, translateDBError(err)
	}

	return modelRouteFromDB(row), nil
}

// List 从 PostgreSQL 查询模型分页列出 ModelRoute。
func (r *ModelRoute) List(ctx context.Context, params types.RouteListParams) (types.Page[types.Resource[gatewayv1alpha1.ModelRouteSpec]], error) {
	return listRoutePage(
		ctx,
		r.pool,
		params,
		postgres.RuleBackendFilter,
		func(ctx context.Context, q *dbgen.Queries, p routePageQuery) (int64, error) {
			return q.CountModelRoutes(ctx, dbgen.CountModelRoutesParams{
				Namespace:     p.Namespace,
				DisplayName:   p.DisplayName,
				GatewayFilter: p.GatewayFilter,
				BackendFilter: p.BackendFilter,
			})
		},
		func(ctx context.Context, q *dbgen.Queries, p routePageQuery) ([]dbgen.ModelRoute, error) {
			return q.ListModelRoutes(ctx, dbgen.ListModelRoutesParams{
				Namespace:     p.Namespace,
				DisplayName:   p.DisplayName,
				GatewayFilter: p.GatewayFilter,
				BackendFilter: p.BackendFilter,
				PageLimit:     p.Limit,
				PageOffset:    p.Offset,
			})
		},
		modelRouteFromDB,
	)
}

// Update 核对当前版本并在 API Server 完整替换 ModelRoute Spec。
func (r *ModelRoute) Update(ctx context.Context, namespace, name, version string, spec gatewayv1alpha1.ModelRouteSpec) (types.Resource[gatewayv1alpha1.ModelRouteSpec], error) {
	return updateResource(
		ctx,
		r.client.ModelRoutes(namespace),
		name,
		version,
		func(obj *gatewayv1alpha1.ModelRoute) { obj.Spec = *spec.DeepCopy() },
		modelRouteSpec,
	)
}

// Delete 从 API Server 删除指定 ModelRoute。
func (r *ModelRoute) Delete(ctx context.Context, namespace, name string) error {
	return deleteResource(ctx, r.client.ModelRoutes(namespace), name)
}

func modelRouteSpec(obj *gatewayv1alpha1.ModelRoute) gatewayv1alpha1.ModelRouteSpec {
	return *obj.Spec.DeepCopy()
}
