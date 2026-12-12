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

// ModelRoute 将写入交给 API Server，将查询交给 MySQL 投影。
type ModelRoute struct {
	client gatewayclient.ModelRoutesGetter
	store  *mysql.Store
}

// ModelRouteListParams 保存路由分页、展示名称包含匹配、Gateway 和后端精确筛选条件。
type ModelRouteListParams struct {
	Namespace   string
	PageSize    int32
	PageNum     int32
	DisplayName string
	GatewayName string
	BackendName string
}

// WithDefaultPagination supplies the API default page when the caller omits it.
func (p ModelRouteListParams) WithDefaultPagination() ModelRouteListParams {
	if p.PageSize == 0 {
		p.PageSize = 50
	}

	if p.PageNum == 0 {
		p.PageNum = 1
	}

	return p
}

// NewModelRoute 创建 ModelRoute Repository。
func NewModelRoute(client gatewayclient.ModelRoutesGetter, store *mysql.Store) *ModelRoute {
	return &ModelRoute{client: client, store: store}
}

// Create 创建 ModelRoute，并返回 API Server 保存后的业务状态。
func (r *ModelRoute) Create(
	ctx context.Context,
	namespace, name string,
	spec gatewayv1alpha1.ModelRouteSpec,
) (Resource[gatewayv1alpha1.ModelRouteSpec], error) {
	created, err := r.client.ModelRoutes(namespace).Create(ctx, &gatewayv1alpha1.ModelRoute{
		ObjectMeta: metav1.ObjectMeta{Namespace: namespace, Name: name},
		Spec:       *spec.DeepCopy(),
	}, metav1.CreateOptions{})
	if err != nil {
		return Resource[gatewayv1alpha1.ModelRouteSpec]{}, translateResourceError(err)
	}

	return modelRouteFromAPI(created), nil
}

// Get 从 MySQL 查询模型读取指定 ModelRoute。
func (r *ModelRoute) Get(
	ctx context.Context,
	namespace, name string,
) (Resource[gatewayv1alpha1.ModelRouteSpec], error) {
	route, err := r.store.GetModelRoute(ctx, namespace, name)
	if err != nil {
		if errors.Is(err, mysql.ErrNotFound) {
			return Resource[gatewayv1alpha1.ModelRouteSpec]{}, fmt.Errorf("%w: %w", ErrNotFound, err)
		}

		return Resource[gatewayv1alpha1.ModelRouteSpec]{}, err
	}

	return modelRouteFromMySQL(route), nil
}

// List 从 MySQL 查询模型按页码读取 ModelRoute。
func (r *ModelRoute) List(
	ctx context.Context,
	params ModelRouteListParams,
) (Page[Resource[gatewayv1alpha1.ModelRouteSpec]], error) {
	result, err := r.store.ListModelRoutes(ctx, mysql.ModelRouteListParams{
		Namespace:   params.Namespace,
		PageSize:    params.PageSize,
		PageNum:     params.PageNum,
		DisplayName: params.DisplayName,
		GatewayName: params.GatewayName,
		BackendName: params.BackendName,
	})
	if err != nil {
		return Page[Resource[gatewayv1alpha1.ModelRouteSpec]]{}, err
	}

	routes := make([]Resource[gatewayv1alpha1.ModelRouteSpec], len(result.Items))
	for i, route := range result.Items {
		routes[i] = modelRouteFromMySQL(route)
	}

	return Page[Resource[gatewayv1alpha1.ModelRouteSpec]]{Items: routes, TotalCount: result.TotalCount}, nil
}

// Update 使用 API Server 当前对象核对版本，并替换 ModelRoute 的可编辑配置。
func (r *ModelRoute) Update(
	ctx context.Context,
	namespace, name, version string,
	spec gatewayv1alpha1.ModelRouteSpec,
) (Resource[gatewayv1alpha1.ModelRouteSpec], error) {
	current, err := r.client.ModelRoutes(namespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return Resource[gatewayv1alpha1.ModelRouteSpec]{}, translateResourceError(err)
	}

	if current.ResourceVersion != version {
		return Resource[gatewayv1alpha1.ModelRouteSpec]{}, ErrConflict
	}

	current.Spec = *spec.DeepCopy()
	updated, err := r.client.ModelRoutes(namespace).Update(ctx, current, metav1.UpdateOptions{})
	if err != nil {
		return Resource[gatewayv1alpha1.ModelRouteSpec]{}, translateResourceError(err)
	}

	return modelRouteFromAPI(updated), nil
}

// Delete 删除指定 ModelRoute。
func (r *ModelRoute) Delete(ctx context.Context, namespace, name string) error {
	return translateResourceError(r.client.ModelRoutes(namespace).Delete(ctx, name, metav1.DeleteOptions{}))
}

func modelRouteFromAPI(route *gatewayv1alpha1.ModelRoute) Resource[gatewayv1alpha1.ModelRouteSpec] {
	spec := route.Spec.DeepCopy()

	return Resource[gatewayv1alpha1.ModelRouteSpec]{Namespace: route.Namespace, Name: route.Name, Version: route.ResourceVersion, CreateTime: route.CreationTimestamp.Time, Spec: *spec}
}

func modelRouteFromMySQL(route mysql.ModelRoute) Resource[gatewayv1alpha1.ModelRouteSpec] {
	result := Resource[gatewayv1alpha1.ModelRouteSpec]{Namespace: route.Namespace, Name: route.Name, Version: route.Version, CreateTime: route.CreatedAt}
	result.Spec.DisplayName = route.DisplayName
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
			target.BackendRefs = append(target.BackendRefs, gatewayv1alpha1.AIBackendReference{
				Name:              ref.Name,
				ModelNameOverride: ref.ModelNameOverride,
			})
		}

		result.Spec.Rules = append(result.Spec.Rules, target)
	}

	return result
}
