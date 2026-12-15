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

// HTTPRoute 负责 HTTPRoute 资源的写入（API Server）与投影读取（PostgreSQL）。
type HTTPRoute struct {
	client  gatewayclient.HTTPRoutesGetter
	pool    postgres.Pool
	queries *dbgen.Queries
}

// NewHTTPRoute 创建 HTTPRoute 存储门面。
func NewHTTPRoute(client gatewayclient.HTTPRoutesGetter, pool postgres.Pool) *HTTPRoute {
	return &HTTPRoute{client: client, pool: pool, queries: newQueries(pool)}
}

// Create 在 API Server 创建 HTTPRoute 并返回服务端保存后的状态。
func (r *HTTPRoute) Create(ctx context.Context, namespace, name string, spec gatewayv1alpha1.HTTPRouteSpec) (types.Resource[gatewayv1alpha1.HTTPRouteSpec], error) {
	item := &gatewayv1alpha1.HTTPRoute{
		ObjectMeta: metav1.ObjectMeta{Namespace: namespace, Name: name},
		Spec:       *spec.DeepCopy(),
	}

	return createResource(ctx, r.client.HTTPRoutes(namespace), item, httpRouteSpec)
}

// Get 从 PostgreSQL 查询模型读取单个 HTTPRoute。
func (r *HTTPRoute) Get(ctx context.Context, namespace, name string) (types.Resource[gatewayv1alpha1.HTTPRouteSpec], error) {
	row, err := r.queries.GetHTTPRoute(ctx, dbgen.GetHTTPRouteParams{Namespace: namespace, Name: name})
	if err != nil {
		return types.Resource[gatewayv1alpha1.HTTPRouteSpec]{}, translateDBError(err)
	}

	return httpRouteFromDB(row), nil
}

// List 从 PostgreSQL 查询模型分页列出 HTTPRoute。
func (r *HTTPRoute) List(ctx context.Context, params types.RouteListParams) (types.Page[types.Resource[gatewayv1alpha1.HTTPRouteSpec]], error) {
	return listRoutePage(
		ctx,
		r.pool,
		params,
		postgres.RuleBackendFilter,
		func(ctx context.Context, q *dbgen.Queries, p routePageQuery) (int64, error) {
			return q.CountHTTPRoutes(ctx, dbgen.CountHTTPRoutesParams{
				Namespace:     p.Namespace,
				DisplayName:   p.DisplayName,
				GatewayFilter: p.GatewayFilter,
				BackendFilter: p.BackendFilter,
			})
		},
		func(ctx context.Context, q *dbgen.Queries, p routePageQuery) ([]dbgen.HTTPRoute, error) {
			return q.ListHTTPRoutes(ctx, dbgen.ListHTTPRoutesParams{
				Namespace:     p.Namespace,
				DisplayName:   p.DisplayName,
				GatewayFilter: p.GatewayFilter,
				BackendFilter: p.BackendFilter,
				PageLimit:     p.Limit,
				PageOffset:    p.Offset,
			})
		},
		httpRouteFromDB,
	)
}

// Update 核对当前版本并在 API Server 完整替换 HTTPRoute Spec。
func (r *HTTPRoute) Update(ctx context.Context, namespace, name, version string, spec gatewayv1alpha1.HTTPRouteSpec) (types.Resource[gatewayv1alpha1.HTTPRouteSpec], error) {
	return updateResource(
		ctx,
		r.client.HTTPRoutes(namespace),
		name,
		version,
		func(obj *gatewayv1alpha1.HTTPRoute) { obj.Spec = *spec.DeepCopy() },
		httpRouteSpec,
	)
}

// Delete 从 API Server 删除指定 HTTPRoute。
func (r *HTTPRoute) Delete(ctx context.Context, namespace, name string) error {
	return deleteResource(ctx, r.client.HTTPRoutes(namespace), name)
}

func httpRouteSpec(obj *gatewayv1alpha1.HTTPRoute) gatewayv1alpha1.HTTPRouteSpec {
	return *obj.Spec.DeepCopy()
}
