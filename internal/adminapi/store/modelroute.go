package store

import (
	"context"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/lgc202/ingate/internal/adminapi/errno"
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
	var queries *dbgen.Queries
	if pool != nil {
		queries = dbgen.New(pool)
	}

	return &ModelRoute{client: client, pool: pool, queries: queries}
}

// Create 在 API Server 创建 ModelRoute 并返回服务端保存后的状态。
func (r *ModelRoute) Create(ctx context.Context, namespace, name string, spec gatewayv1alpha1.ModelRouteSpec) (types.Resource[gatewayv1alpha1.ModelRouteSpec], error) {
	item := &gatewayv1alpha1.ModelRoute{
		ObjectMeta: metav1.ObjectMeta{Namespace: namespace, Name: name},
		Spec:       *spec.DeepCopy(),
	}

	created, err := r.client.ModelRoutes(namespace).Create(ctx, item, metav1.CreateOptions{})
	if err != nil {
		return types.Resource[gatewayv1alpha1.ModelRouteSpec]{}, translateK8sError(err)
	}

	return resourceFromObject(created, *created.Spec.DeepCopy()), nil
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

	var total int64
	var rows []dbgen.ModelRoute
	err = postgres.ReadOnlyTx(ctx, r.pool, func(q *dbgen.Queries) error {
		var err error
		total, err = q.CountModelRoutes(ctx, dbgen.CountModelRoutesParams{
			Namespace:     params.Namespace,
			DisplayName:   displayName,
			GatewayFilter: gatewayFilter,
			BackendFilter: backendFilter,
		})
		if err != nil {
			return err
		}

		rows, err = q.ListModelRoutes(ctx, dbgen.ListModelRoutesParams{
			Namespace:     params.Namespace,
			DisplayName:   displayName,
			GatewayFilter: gatewayFilter,
			BackendFilter: backendFilter,
			PageLimit:     limit,
			PageOffset:    offset,
		})

		return err
	})
	if err != nil {
		return types.Page[types.Resource[gatewayv1alpha1.ModelRouteSpec]]{}, err
	}

	items := make([]types.Resource[gatewayv1alpha1.ModelRouteSpec], len(rows))
	for i, row := range rows {
		items[i] = modelRouteFromDB(row)
	}

	return types.Page[types.Resource[gatewayv1alpha1.ModelRouteSpec]]{Items: items, TotalCount: total}, nil
}

// Update 核对当前版本并在 API Server 完整替换 ModelRoute Spec。
func (r *ModelRoute) Update(ctx context.Context, namespace, name, version string, spec gatewayv1alpha1.ModelRouteSpec) (types.Resource[gatewayv1alpha1.ModelRouteSpec], error) {
	current, err := r.client.ModelRoutes(namespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return types.Resource[gatewayv1alpha1.ModelRouteSpec]{}, translateK8sError(err)
	}

	if current.ResourceVersion != version {
		return types.Resource[gatewayv1alpha1.ModelRouteSpec]{}, errno.ErrConflict
	}

	next := current.DeepCopy()
	next.Spec = *spec.DeepCopy()

	updated, err := r.client.ModelRoutes(namespace).Update(ctx, next, metav1.UpdateOptions{})
	if err != nil {
		return types.Resource[gatewayv1alpha1.ModelRouteSpec]{}, translateK8sError(err)
	}

	return resourceFromObject(updated, *updated.Spec.DeepCopy()), nil
}

// Delete 从 API Server 删除指定 ModelRoute。
func (r *ModelRoute) Delete(ctx context.Context, namespace, name string) error {
	return translateK8sError(r.client.ModelRoutes(namespace).Delete(ctx, name, metav1.DeleteOptions{}))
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
