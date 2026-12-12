package repository

import (
	"context"
	"errors"
	"fmt"
	"slices"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/utils/ptr"

	"github.com/lgc202/ingate/internal/pkg/projection/mysql"
	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
	gatewayclient "github.com/lgc202/ingate/pkg/generated/clientset/versioned/typed/gateway/v1alpha1"
)

// MCPRoute 将写入交给 API Server，将查询交给 MySQL 投影。
type MCPRoute struct {
	client gatewayclient.MCPRoutesGetter
	store  *mysql.Store
}

// MCPRouteListParams 保存路由分页、展示名称包含匹配、Gateway 和 MCP 服务精确筛选条件。
type MCPRouteListParams struct {
	Namespace   string
	PageSize    int32
	PageNum     int32
	DisplayName string
	GatewayName string
	BackendName string
}

// WithDefaultPagination supplies the API default page when the caller omits it.
func (p MCPRouteListParams) WithDefaultPagination() MCPRouteListParams {
	if p.PageSize == 0 {
		p.PageSize = 50
	}

	if p.PageNum == 0 {
		p.PageNum = 1
	}

	return p
}

// NewMCPRoute 创建 MCPRoute Repository。
func NewMCPRoute(client gatewayclient.MCPRoutesGetter, store *mysql.Store) *MCPRoute {
	return &MCPRoute{client: client, store: store}
}

// Create 创建 MCPRoute，并返回 API Server 保存后的业务状态。
func (r *MCPRoute) Create(
	ctx context.Context,
	namespace, name string,
	spec gatewayv1alpha1.MCPRouteSpec,
) (Resource[gatewayv1alpha1.MCPRouteSpec], error) {
	created, err := r.client.MCPRoutes(namespace).Create(ctx, &gatewayv1alpha1.MCPRoute{
		ObjectMeta: metav1.ObjectMeta{Namespace: namespace, Name: name},
		Spec:       *spec.DeepCopy(),
	}, metav1.CreateOptions{})
	if err != nil {
		return Resource[gatewayv1alpha1.MCPRouteSpec]{}, translateResourceError(err)
	}

	return mcpRouteFromAPI(created), nil
}

// Get 从 MySQL 查询模型读取指定 MCPRoute。
func (r *MCPRoute) Get(
	ctx context.Context,
	namespace, name string,
) (Resource[gatewayv1alpha1.MCPRouteSpec], error) {
	route, err := r.store.GetMCPRoute(ctx, namespace, name)
	if err != nil {
		if errors.Is(err, mysql.ErrNotFound) {
			return Resource[gatewayv1alpha1.MCPRouteSpec]{}, fmt.Errorf("%w: %w", ErrNotFound, err)
		}

		return Resource[gatewayv1alpha1.MCPRouteSpec]{}, err
	}

	return mcpRouteFromMySQL(route), nil
}

// List 从 MySQL 查询模型按页码读取 MCPRoute。
func (r *MCPRoute) List(
	ctx context.Context,
	params MCPRouteListParams,
) (Page[Resource[gatewayv1alpha1.MCPRouteSpec]], error) {
	result, err := r.store.ListMCPRoutes(ctx, mysql.MCPRouteListParams{
		Namespace:   params.Namespace,
		PageSize:    params.PageSize,
		PageNum:     params.PageNum,
		DisplayName: params.DisplayName,
		GatewayName: params.GatewayName,
		BackendName: params.BackendName,
	})
	if err != nil {
		return Page[Resource[gatewayv1alpha1.MCPRouteSpec]]{}, err
	}

	routes := make([]Resource[gatewayv1alpha1.MCPRouteSpec], len(result.Items))
	for i, route := range result.Items {
		routes[i] = mcpRouteFromMySQL(route)
	}

	return Page[Resource[gatewayv1alpha1.MCPRouteSpec]]{Items: routes, TotalCount: result.TotalCount}, nil
}

// Update 使用 API Server 当前对象核对版本，并替换 MCPRoute 的可编辑配置。
func (r *MCPRoute) Update(
	ctx context.Context,
	namespace, name, version string,
	spec gatewayv1alpha1.MCPRouteSpec,
) (Resource[gatewayv1alpha1.MCPRouteSpec], error) {
	current, err := r.client.MCPRoutes(namespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return Resource[gatewayv1alpha1.MCPRouteSpec]{}, translateResourceError(err)
	}

	if current.ResourceVersion != version {
		return Resource[gatewayv1alpha1.MCPRouteSpec]{}, ErrConflict
	}

	current.Spec = *spec.DeepCopy()
	updated, err := r.client.MCPRoutes(namespace).Update(ctx, current, metav1.UpdateOptions{})
	if err != nil {
		return Resource[gatewayv1alpha1.MCPRouteSpec]{}, translateResourceError(err)
	}

	return mcpRouteFromAPI(updated), nil
}

// Delete 删除指定 MCPRoute。
func (r *MCPRoute) Delete(ctx context.Context, namespace, name string) error {
	return translateResourceError(r.client.MCPRoutes(namespace).Delete(ctx, name, metav1.DeleteOptions{}))
}

func mcpRouteFromAPI(route *gatewayv1alpha1.MCPRoute) Resource[gatewayv1alpha1.MCPRouteSpec] {
	spec := route.Spec.DeepCopy()

	return Resource[gatewayv1alpha1.MCPRouteSpec]{Namespace: route.Namespace, Name: route.Name, Version: route.ResourceVersion, CreateTime: route.CreationTimestamp.Time, Spec: *spec}
}

func mcpRouteFromMySQL(route mysql.MCPRoute) Resource[gatewayv1alpha1.MCPRouteSpec] {
	result := Resource[gatewayv1alpha1.MCPRouteSpec]{Namespace: route.Namespace, Name: route.Name, Version: route.Version, CreateTime: route.CreatedAt}
	result.Spec.DisplayName = route.DisplayName
	result.Spec.Path = ptr.To(route.Path)

	for _, ref := range route.Parents {
		result.Spec.ParentRefs = append(result.Spec.ParentRefs, gatewayv1alpha1.ParentReference{
			Name:        ref.Name,
			SectionName: ref.SectionName,
		})
	}

	for _, ref := range route.BackendRefs {
		result.Spec.BackendRefs = append(result.Spec.BackendRefs, gatewayv1alpha1.MCPBackendReference{
			Name:       ref.Name,
			ToolPrefix: ref.ToolPrefix,
			Tools:      slices.Clone(ref.Tools),
		})
	}

	if auth := route.Authentication; auth != nil {
		result.Spec.Authentication = &gatewayv1alpha1.MCPRouteAuthentication{Mode: gatewayv1alpha1.ClientAuthMode(auth.Mode)}
		for _, grant := range auth.Grants {
			result.Spec.Authentication.Grants = append(result.Spec.Authentication.Grants, gatewayv1alpha1.MCPRouteGrant{
				ConsumerName: grant.ConsumerName,
				Tools:        slices.Clone(grant.Tools),
			})
		}
	}

	return result
}
