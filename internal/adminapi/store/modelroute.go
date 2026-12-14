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

// NewModelRoutes 创建 ModelRoute 存储门面。
func NewModelRoutes(client gatewayclient.ModelRoutesGetter, pool postgres.Pool) *ModelRoute {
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
	gatewayFilter, err := postgres.GatewayFilter(params.GatewayName)
	if err != nil {
		return types.Page[types.Resource[gatewayv1alpha1.ModelRouteSpec]]{}, err
	}

	backendFilter, err := postgres.RuleBackendFilter(params.BackendName)
	if err != nil {
		return types.Page[types.Resource[gatewayv1alpha1.ModelRouteSpec]]{}, err
	}

	displayName := postgres.LikePattern(params.DisplayName)
	limit, offset := postgres.PageBounds(params.PageSize, params.PageNum)

	return listProjectedPage(
		ctx,
		r.pool,
		func(ctx context.Context, q *dbgen.Queries) (int64, error) {
			return q.CountModelRoutes(ctx, dbgen.CountModelRoutesParams{
				Namespace:     params.Namespace,
				DisplayName:   displayName,
				GatewayFilter: gatewayFilter,
				BackendFilter: backendFilter,
			})
		},
		func(ctx context.Context, q *dbgen.Queries) ([]dbgen.ModelRoute, error) {
			return q.ListModelRoutes(ctx, dbgen.ListModelRoutesParams{
				Namespace:     params.Namespace,
				DisplayName:   displayName,
				GatewayFilter: gatewayFilter,
				BackendFilter: backendFilter,
				PageLimit:     limit,
				PageOffset:    offset,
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
	return translateK8sError(r.client.ModelRoutes(namespace).Delete(ctx, name, metav1.DeleteOptions{}))
}

func modelRouteSpec(obj *gatewayv1alpha1.ModelRoute) gatewayv1alpha1.ModelRouteSpec {
	return *obj.Spec.DeepCopy()
}

func modelRouteFromDB(route dbgen.ModelRoute) types.Resource[gatewayv1alpha1.ModelRouteSpec] {
	result := types.Resource[gatewayv1alpha1.ModelRouteSpec]{
		Namespace:  route.Namespace,
		Name:       route.Name,
		Version:    route.Version,
		CreateTime: route.CreatedAt,
	}
	result.Spec.DisplayName = route.DisplayName
	result.Spec.RateLimit = rateLimitFromDB(route.RateLimit)
	if authentication := route.Authentication; authentication != nil {
		result.Spec.Authentication = &gatewayv1alpha1.ModelRouteAuthentication{
			Mode: gatewayv1alpha1.ClientAuthMode(authentication.Mode),
		}
		for _, grant := range authentication.Grants {
			result.Spec.Authentication.Grants = append(result.Spec.Authentication.Grants, gatewayv1alpha1.ModelRouteGrant{
				ConsumerName: grant.ConsumerName,
				Models:       grant.Models,
			})
		}
	}

	for _, ref := range route.Parents {
		result.Spec.ParentRefs = append(result.Spec.ParentRefs, gatewayv1alpha1.ParentReference{
			Name:        ref.Name,
			SectionName: ref.SectionName,
		})
	}

	for _, rule := range route.Rules {
		target := gatewayv1alpha1.ModelRouteRule{Name: rule.Name}
		for _, match := range rule.Matches {
			condition := gatewayv1alpha1.ModelRouteMatch{}
			for _, header := range match.Headers {
				condition.Headers = append(condition.Headers, gatewayv1alpha1.HTTPHeaderMatch{
					Name:  header.Name,
					Type:  gatewayv1alpha1.HeaderMatchType(header.Type),
					Value: header.Value,
				})
			}

			target.Matches = append(target.Matches, condition)
		}

		for _, ref := range rule.BackendRefs {
			var weight *int32
			if ref.Weight != nil {
				w := *ref.Weight
				weight = &w
			}

			target.BackendRefs = append(target.BackendRefs, gatewayv1alpha1.AIBackendReference{
				Name:              ref.Name,
				ModelNameOverride: ref.ModelNameOverride,
				Weight:            weight,
				Priority:          ref.Priority,
			})
		}

		result.Spec.Rules = append(result.Spec.Rules, target)
	}

	return result
}
