package store

import (
	"context"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/lgc202/ingate/internal/adminapi/errno"
	"github.com/lgc202/ingate/internal/adminapi/types"
	"github.com/lgc202/ingate/internal/pkg/projection"
	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
	gatewayclient "github.com/lgc202/ingate/pkg/generated/clientset/versioned/typed/gateway/v1alpha1"
)

// HTTPRoute 负责 HTTPRoute 资源的写入（API Server）与投影读取（MySQL）。
type HTTPRoute struct {
	client    gatewayclient.HTTPRoutesGetter
	projected *projection.Store
}

// NewHTTPRoutes 创建 HTTPRoute 存储门面。
func NewHTTPRoutes(client gatewayclient.HTTPRoutesGetter, projected *projection.Store) *HTTPRoute {
	return &HTTPRoute{client: client, projected: projected}
}

// Create 在 API Server 创建 HTTPRoute 并返回服务端保存后的状态。
func (r *HTTPRoute) Create(ctx context.Context, namespace, name string, spec gatewayv1alpha1.HTTPRouteSpec) (types.Resource[gatewayv1alpha1.HTTPRouteSpec], error) {
	item := &gatewayv1alpha1.HTTPRoute{
		ObjectMeta: metav1.ObjectMeta{Namespace: namespace, Name: name},
		Spec:       *spec.DeepCopy(),
	}

	created, err := r.client.HTTPRoutes(namespace).Create(ctx, item, metav1.CreateOptions{})
	if err != nil {
		return types.Resource[gatewayv1alpha1.HTTPRouteSpec]{}, translateK8sError(err)
	}

	return resourceFromObject(created, *created.Spec.DeepCopy()), nil
}

// Get 从 MySQL 查询模型读取单个 HTTPRoute。
func (r *HTTPRoute) Get(ctx context.Context, namespace, name string) (types.Resource[gatewayv1alpha1.HTTPRouteSpec], error) {
	row, err := r.projected.GetHTTPRoute(ctx, namespace, name)
	if err != nil {
		return types.Resource[gatewayv1alpha1.HTTPRouteSpec]{}, translateProjectedError(err)
	}

	return httpRouteFromMySQL(row), nil
}

// List 从 MySQL 查询模型分页列出 HTTPRoute。
func (r *HTTPRoute) List(ctx context.Context, params types.RouteListParams) (types.Page[types.Resource[gatewayv1alpha1.HTTPRouteSpec]], error) {
	result, err := r.projected.ListHTTPRoutes(ctx, projection.RouteListParams{
		Namespace:   params.Namespace,
		PageSize:    params.PageSize,
		PageNum:     params.PageNum,
		DisplayName: params.DisplayName,
		GatewayName: params.GatewayName,
		BackendName: params.BackendName,
	})
	if err != nil {
		return types.Page[types.Resource[gatewayv1alpha1.HTTPRouteSpec]]{}, err
	}

	items := make([]types.Resource[gatewayv1alpha1.HTTPRouteSpec], len(result.Items))
	for i, row := range result.Items {
		items[i] = httpRouteFromMySQL(row)
	}

	return types.Page[types.Resource[gatewayv1alpha1.HTTPRouteSpec]]{Items: items, TotalCount: result.TotalCount}, nil
}

// Update 核对当前版本并在 API Server 完整替换 HTTPRoute Spec。
func (r *HTTPRoute) Update(ctx context.Context, namespace, name, version string, spec gatewayv1alpha1.HTTPRouteSpec) (types.Resource[gatewayv1alpha1.HTTPRouteSpec], error) {
	current, err := r.client.HTTPRoutes(namespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return types.Resource[gatewayv1alpha1.HTTPRouteSpec]{}, translateK8sError(err)
	}

	if current.ResourceVersion != version {
		return types.Resource[gatewayv1alpha1.HTTPRouteSpec]{}, errno.ErrConflict
	}

	next := current.DeepCopy()
	next.Spec = *spec.DeepCopy()

	updated, err := r.client.HTTPRoutes(namespace).Update(ctx, next, metav1.UpdateOptions{})
	if err != nil {
		return types.Resource[gatewayv1alpha1.HTTPRouteSpec]{}, translateK8sError(err)
	}

	return resourceFromObject(updated, *updated.Spec.DeepCopy()), nil
}

// Delete 从 API Server 删除指定 HTTPRoute。
func (r *HTTPRoute) Delete(ctx context.Context, namespace, name string) error {
	return translateK8sError(r.client.HTTPRoutes(namespace).Delete(ctx, name, metav1.DeleteOptions{}))
}

func httpRouteFromMySQL(route projection.HTTPRoute) types.Resource[gatewayv1alpha1.HTTPRouteSpec] {
	result := types.Resource[gatewayv1alpha1.HTTPRouteSpec]{
		Namespace:  route.Namespace,
		Name:       route.Name,
		CreateTime: route.CreatedAt,
		Version:    route.Version,
	}
	result.Spec.DisplayName = route.DisplayName
	result.Spec.RateLimit = httpRouteRateLimitFromMySQL(route.RateLimit)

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

func httpRouteRateLimitFromMySQL(config *projection.HTTPRouteRateLimit) *gatewayv1alpha1.RouteRateLimitConfig {
	if config == nil {
		return nil
	}

	rules := make([]gatewayv1alpha1.RateLimitRule, len(config.Rules))
	for i, rule := range config.Rules {
		rules[i] = gatewayv1alpha1.RateLimitRule{
			Name:   rule.Name,
			Metric: gatewayv1alpha1.RateLimitMetric(rule.Metric),
			Window: gatewayv1alpha1.RateLimitWindow(rule.Window),
			Limit:  rule.Limit,
		}
	}

	return &gatewayv1alpha1.RouteRateLimitConfig{
		FailureMode: gatewayv1alpha1.RateLimitFailureMode(config.FailureMode),
		Rules:       rules,
	}
}
