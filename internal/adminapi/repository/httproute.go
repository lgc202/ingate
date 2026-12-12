package repository

import (
	"context"
	"errors"
	"fmt"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/lgc202/ingate/internal/pkg/projection/mysql"
	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
	gatewayclient "github.com/lgc202/ingate/pkg/generated/clientset/versioned/typed/gateway/v1alpha1"
)

// HTTPRoute 将写入交给 API Server，将查询交给 MySQL 投影。
type HTTPRoute struct {
	client gatewayclient.HTTPRoutesGetter
	store  *mysql.Store
}

// HTTPRouteListParams 保存路由分页、展示名称包含匹配、Gateway 和后端精确筛选条件。
type HTTPRouteListParams struct {
	Namespace   string
	PageSize    int32
	PageNum     int32
	DisplayName string
	GatewayName string
	BackendName string
}

// WithDefaultPagination supplies the API default page when the caller omits it.
func (p HTTPRouteListParams) WithDefaultPagination() HTTPRouteListParams {
	if p.PageSize == 0 {
		p.PageSize = 50
	}

	if p.PageNum == 0 {
		p.PageNum = 1
	}

	return p
}

// NewHTTPRoute 创建 HTTPRoute Repository。
func NewHTTPRoute(client gatewayclient.HTTPRoutesGetter, store *mysql.Store) *HTTPRoute {
	return &HTTPRoute{client: client, store: store}
}

// Create 创建 HTTPRoute，并返回 API Server 保存后的业务状态。
func (r *HTTPRoute) Create(
	ctx context.Context,
	namespace, name string,
	spec gatewayv1alpha1.HTTPRouteSpec,
) (Resource[gatewayv1alpha1.HTTPRouteSpec], error) {
	created, err := r.client.HTTPRoutes(namespace).Create(ctx, &gatewayv1alpha1.HTTPRoute{
		ObjectMeta: metav1.ObjectMeta{Namespace: namespace, Name: name},
		Spec:       *spec.DeepCopy(),
	}, metav1.CreateOptions{})
	if err != nil {
		return Resource[gatewayv1alpha1.HTTPRouteSpec]{}, translateResourceError(err)
	}

	return routeFromAPI(created), nil
}

// Get 从 MySQL 查询模型读取指定 HTTPRoute。
func (r *HTTPRoute) Get(
	ctx context.Context,
	namespace, name string,
) (Resource[gatewayv1alpha1.HTTPRouteSpec], error) {
	route, err := r.store.GetHTTPRoute(ctx, namespace, name)
	if err != nil {
		if errors.Is(err, mysql.ErrNotFound) {
			return Resource[gatewayv1alpha1.HTTPRouteSpec]{}, fmt.Errorf("%w: %w", ErrNotFound, err)
		}

		return Resource[gatewayv1alpha1.HTTPRouteSpec]{}, err
	}

	return routeFromMySQL(route), nil
}

// List 从 MySQL 查询模型按页码读取 HTTPRoute。
func (r *HTTPRoute) List(
	ctx context.Context,
	params HTTPRouteListParams,
) (Page[Resource[gatewayv1alpha1.HTTPRouteSpec]], error) {
	result, err := r.store.ListHTTPRoutes(ctx, mysql.HTTPRouteListParams{
		Namespace:   params.Namespace,
		PageSize:    params.PageSize,
		PageNum:     params.PageNum,
		DisplayName: params.DisplayName,
		GatewayName: params.GatewayName,
		BackendName: params.BackendName,
	})
	if err != nil {
		return Page[Resource[gatewayv1alpha1.HTTPRouteSpec]]{}, err
	}

	routes := make([]Resource[gatewayv1alpha1.HTTPRouteSpec], len(result.Items))
	for i, route := range result.Items {
		routes[i] = routeFromMySQL(route)
	}

	return Page[Resource[gatewayv1alpha1.HTTPRouteSpec]]{Items: routes, TotalCount: result.TotalCount}, nil
}

// Update 使用 API Server 当前对象核对版本，并替换 HTTPRoute 的可编辑配置。
func (r *HTTPRoute) Update(
	ctx context.Context,
	namespace, name, version string,
	spec gatewayv1alpha1.HTTPRouteSpec,
) (Resource[gatewayv1alpha1.HTTPRouteSpec], error) {
	current, err := r.client.HTTPRoutes(namespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return Resource[gatewayv1alpha1.HTTPRouteSpec]{}, translateResourceError(err)
	}

	if current.ResourceVersion != version {
		return Resource[gatewayv1alpha1.HTTPRouteSpec]{}, ErrConflict
	}

	current.Spec = *spec.DeepCopy()
	updated, err := r.client.HTTPRoutes(namespace).Update(ctx, current, metav1.UpdateOptions{})
	if err != nil {
		return Resource[gatewayv1alpha1.HTTPRouteSpec]{}, translateResourceError(err)
	}

	return routeFromAPI(updated), nil
}

// Delete 删除指定 HTTPRoute。
func (r *HTTPRoute) Delete(ctx context.Context, namespace, name string) error {
	return translateResourceError(r.client.HTTPRoutes(namespace).Delete(ctx, name, metav1.DeleteOptions{}))
}

func routeFromAPI(route *gatewayv1alpha1.HTTPRoute) Resource[gatewayv1alpha1.HTTPRouteSpec] {
	spec := route.DeepCopy().Spec

	return Resource[gatewayv1alpha1.HTTPRouteSpec]{Namespace: route.Namespace, Name: route.Name, Version: route.ResourceVersion, CreateTime: route.CreationTimestamp.Time, Spec: spec}
}

func routeFromMySQL(route mysql.HTTPRoute) Resource[gatewayv1alpha1.HTTPRouteSpec] {
	result := Resource[gatewayv1alpha1.HTTPRouteSpec]{Namespace: route.Namespace, Name: route.Name, CreateTime: route.CreatedAt, Version: route.Version}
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

func httpRouteRateLimitFromMySQL(config *mysql.HTTPRouteRateLimit) *gatewayv1alpha1.RouteRateLimitConfig {
	if config == nil {
		return nil
	}

	rules := make([]gatewayv1alpha1.RateLimitRule, len(config.Rules))
	for i, rule := range config.Rules {
		rules[i] = gatewayv1alpha1.RateLimitRule{
			Name: rule.Name, Metric: gatewayv1alpha1.RateLimitMetric(rule.Metric),
			Window: gatewayv1alpha1.RateLimitWindow(rule.Window), Limit: rule.Limit,
		}
	}

	return &gatewayv1alpha1.RouteRateLimitConfig{
		FailureMode: gatewayv1alpha1.RateLimitFailureMode(config.FailureMode),
		Rules:       rules,
	}
}
