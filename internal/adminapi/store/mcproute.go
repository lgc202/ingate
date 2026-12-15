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

// MCPRoute 负责 MCPRoute 资源的写入（API Server）与投影读取（PostgreSQL）。
type MCPRoute struct {
	client  gatewayclient.MCPRoutesGetter
	pool    postgres.Pool
	queries *dbgen.Queries
}

// NewMCPRoute 创建 MCPRoute 存储门面。
func NewMCPRoute(client gatewayclient.MCPRoutesGetter, pool postgres.Pool) *MCPRoute {
	return &MCPRoute{client: client, pool: pool, queries: newQueries(pool)}
}

// Create 在 API Server 创建 MCPRoute 并返回服务端保存后的状态。
func (r *MCPRoute) Create(ctx context.Context, namespace, name string, spec gatewayv1alpha1.MCPRouteSpec) (types.Resource[gatewayv1alpha1.MCPRouteSpec], error) {
	item := &gatewayv1alpha1.MCPRoute{
		ObjectMeta: metav1.ObjectMeta{Namespace: namespace, Name: name},
		Spec:       *spec.DeepCopy(),
	}

	return createResource(ctx, r.client.MCPRoutes(namespace), item, mcpRouteSpec)
}

// Get 从 PostgreSQL 查询模型读取单个 MCPRoute。
func (r *MCPRoute) Get(ctx context.Context, namespace, name string) (types.Resource[gatewayv1alpha1.MCPRouteSpec], error) {
	row, err := r.queries.GetMCPRoute(ctx, dbgen.GetMCPRouteParams{Namespace: namespace, Name: name})
	if err != nil {
		return types.Resource[gatewayv1alpha1.MCPRouteSpec]{}, translateDBError(err)
	}

	return mcpRouteFromDB(row), nil
}

// List 从 PostgreSQL 查询模型分页列出 MCPRoute。
func (r *MCPRoute) List(ctx context.Context, params types.RouteListParams) (types.Page[types.Resource[gatewayv1alpha1.MCPRouteSpec]], error) {
	return listRoutePage(
		ctx,
		r.pool,
		params,
		postgres.BackendRefFilter,
		func(ctx context.Context, q *dbgen.Queries, p routePageQuery) (int64, error) {
			return q.CountMCPRoutes(ctx, dbgen.CountMCPRoutesParams{
				Namespace:     p.Namespace,
				DisplayName:   p.DisplayName,
				GatewayFilter: p.GatewayFilter,
				BackendFilter: p.BackendFilter,
			})
		},
		func(ctx context.Context, q *dbgen.Queries, p routePageQuery) ([]dbgen.MCPRoute, error) {
			return q.ListMCPRoutes(ctx, dbgen.ListMCPRoutesParams{
				Namespace:     p.Namespace,
				DisplayName:   p.DisplayName,
				GatewayFilter: p.GatewayFilter,
				BackendFilter: p.BackendFilter,
				PageLimit:     p.Limit,
				PageOffset:    p.Offset,
			})
		},
		mcpRouteFromDB,
	)
}

// Update 核对当前版本并在 API Server 完整替换 MCPRoute Spec。
func (r *MCPRoute) Update(ctx context.Context, namespace, name, version string, spec gatewayv1alpha1.MCPRouteSpec) (types.Resource[gatewayv1alpha1.MCPRouteSpec], error) {
	return updateResource(
		ctx,
		r.client.MCPRoutes(namespace),
		name,
		version,
		func(obj *gatewayv1alpha1.MCPRoute) { obj.Spec = *spec.DeepCopy() },
		mcpRouteSpec,
	)
}

// Delete 从 API Server 删除指定 MCPRoute。
func (r *MCPRoute) Delete(ctx context.Context, namespace, name string) error {
	return deleteResource(ctx, r.client.MCPRoutes(namespace), name)
}

func mcpRouteSpec(obj *gatewayv1alpha1.MCPRoute) gatewayv1alpha1.MCPRouteSpec {
	return *obj.Spec.DeepCopy()
}
