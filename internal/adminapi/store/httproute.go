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

// NewHTTPRoutes 创建 HTTPRoute 存储门面。
func NewHTTPRoutes(client gatewayclient.HTTPRoutesGetter, pool postgres.Pool) *HTTPRoute {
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
	gatewayFilter, err := postgres.GatewayFilter(params.GatewayName)
	if err != nil {
		return types.Page[types.Resource[gatewayv1alpha1.HTTPRouteSpec]]{}, err
	}

	backendFilter, err := postgres.RuleBackendFilter(params.BackendName)
	if err != nil {
		return types.Page[types.Resource[gatewayv1alpha1.HTTPRouteSpec]]{}, err
	}

	displayName := postgres.LikePattern(params.DisplayName)
	limit, offset := postgres.PageBounds(params.PageSize, params.PageNum)

	return listProjectedPage(
		ctx,
		r.pool,
		func(ctx context.Context, q *dbgen.Queries) (int64, error) {
			return q.CountHTTPRoutes(ctx, dbgen.CountHTTPRoutesParams{
				Namespace:     params.Namespace,
				DisplayName:   displayName,
				GatewayFilter: gatewayFilter,
				BackendFilter: backendFilter,
			})
		},
		func(ctx context.Context, q *dbgen.Queries) ([]dbgen.HTTPRoute, error) {
			return q.ListHTTPRoutes(ctx, dbgen.ListHTTPRoutesParams{
				Namespace:     params.Namespace,
				DisplayName:   displayName,
				GatewayFilter: gatewayFilter,
				BackendFilter: backendFilter,
				PageLimit:     limit,
				PageOffset:    offset,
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
	return translateK8sError(r.client.HTTPRoutes(namespace).Delete(ctx, name, metav1.DeleteOptions{}))
}

func httpRouteSpec(obj *gatewayv1alpha1.HTTPRoute) gatewayv1alpha1.HTTPRouteSpec {
	return *obj.Spec.DeepCopy()
}

func httpRouteFromDB(route dbgen.HTTPRoute) types.Resource[gatewayv1alpha1.HTTPRouteSpec] {
	result := types.Resource[gatewayv1alpha1.HTTPRouteSpec]{
		Namespace:  route.Namespace,
		Name:       route.Name,
		CreateTime: route.CreatedAt,
		Version:    route.Version,
	}
	result.Spec.DisplayName = route.DisplayName
	result.Spec.RateLimit = rateLimitFromDB(route.RateLimit)

	for _, ref := range route.Parents {
		result.Spec.ParentRefs = append(result.Spec.ParentRefs, gatewayv1alpha1.ParentReference{
			Name:        ref.Name,
			SectionName: ref.SectionName,
		})
	}

	for _, rule := range route.Rules {
		target := gatewayv1alpha1.HTTPRouteRule{Name: rule.Name}
		for _, match := range rule.Matches {
			target.Matches = append(target.Matches, gatewayv1alpha1.HTTPRouteMatch{
				Path: &gatewayv1alpha1.PathMatch{
					Type:  gatewayv1alpha1.PathMatchType(match.PathType),
					Value: match.PathValue,
				},
			})
		}

		for _, ref := range rule.BackendRefs {
			target.BackendRefs = append(target.BackendRefs, gatewayv1alpha1.BackendReference{Name: ref.Name})
		}

		result.Spec.Rules = append(result.Spec.Rules, target)
	}

	return result
}
