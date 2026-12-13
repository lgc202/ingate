package store

import (
	"context"
	"slices"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/utils/ptr"

	"github.com/lgc202/ingate/internal/adminapi/errno"
	"github.com/lgc202/ingate/internal/adminapi/types"
	"github.com/lgc202/ingate/internal/pkg/projection"
	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
	gatewayclient "github.com/lgc202/ingate/pkg/generated/clientset/versioned/typed/gateway/v1alpha1"
)

// MCPRoute 负责 MCPRoute 资源的写入（API Server）与投影读取（MySQL）。
type MCPRoute struct {
	client    gatewayclient.MCPRoutesGetter
	projected *projection.Store
}

// NewMCPRoutes 创建 MCPRoute 存储门面。
func NewMCPRoutes(client gatewayclient.MCPRoutesGetter, projected *projection.Store) *MCPRoute {
	return &MCPRoute{client: client, projected: projected}
}

// Create 在 API Server 创建 MCPRoute 并返回服务端保存后的状态。
func (r *MCPRoute) Create(ctx context.Context, namespace, name string, spec gatewayv1alpha1.MCPRouteSpec) (types.Resource[gatewayv1alpha1.MCPRouteSpec], error) {
	item := &gatewayv1alpha1.MCPRoute{
		ObjectMeta: metav1.ObjectMeta{Namespace: namespace, Name: name},
		Spec:       *spec.DeepCopy(),
	}

	created, err := r.client.MCPRoutes(namespace).Create(ctx, item, metav1.CreateOptions{})
	if err != nil {
		return types.Resource[gatewayv1alpha1.MCPRouteSpec]{}, translateK8sError(err)
	}

	return resourceFromObject(created, *created.Spec.DeepCopy()), nil
}

// Get 从 MySQL 查询模型读取单个 MCPRoute。
func (r *MCPRoute) Get(ctx context.Context, namespace, name string) (types.Resource[gatewayv1alpha1.MCPRouteSpec], error) {
	row, err := r.projected.GetMCPRoute(ctx, namespace, name)
	if err != nil {
		return types.Resource[gatewayv1alpha1.MCPRouteSpec]{}, translateProjectedError(err)
	}

	return mcpRouteFromMySQL(row), nil
}

// List 从 MySQL 查询模型分页列出 MCPRoute。
func (r *MCPRoute) List(ctx context.Context, params types.RouteListParams) (types.Page[types.Resource[gatewayv1alpha1.MCPRouteSpec]], error) {
	result, err := r.projected.ListMCPRoutes(ctx, projection.RouteListParams{
		Namespace:   params.Namespace,
		PageSize:    params.PageSize,
		PageNum:     params.PageNum,
		DisplayName: params.DisplayName,
		GatewayName: params.GatewayName,
		BackendName: params.BackendName,
	})
	if err != nil {
		return types.Page[types.Resource[gatewayv1alpha1.MCPRouteSpec]]{}, err
	}

	items := make([]types.Resource[gatewayv1alpha1.MCPRouteSpec], len(result.Items))
	for i, row := range result.Items {
		items[i] = mcpRouteFromMySQL(row)
	}

	return types.Page[types.Resource[gatewayv1alpha1.MCPRouteSpec]]{Items: items, TotalCount: result.TotalCount}, nil
}

// Update 核对当前版本并在 API Server 完整替换 MCPRoute Spec。
func (r *MCPRoute) Update(ctx context.Context, namespace, name, version string, spec gatewayv1alpha1.MCPRouteSpec) (types.Resource[gatewayv1alpha1.MCPRouteSpec], error) {
	current, err := r.client.MCPRoutes(namespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return types.Resource[gatewayv1alpha1.MCPRouteSpec]{}, translateK8sError(err)
	}

	if current.ResourceVersion != version {
		return types.Resource[gatewayv1alpha1.MCPRouteSpec]{}, errno.ErrConflict
	}

	next := current.DeepCopy()
	next.Spec = *spec.DeepCopy()

	updated, err := r.client.MCPRoutes(namespace).Update(ctx, next, metav1.UpdateOptions{})
	if err != nil {
		return types.Resource[gatewayv1alpha1.MCPRouteSpec]{}, translateK8sError(err)
	}

	return resourceFromObject(updated, *updated.Spec.DeepCopy()), nil
}

// Delete 从 API Server 删除指定 MCPRoute。
func (r *MCPRoute) Delete(ctx context.Context, namespace, name string) error {
	return translateK8sError(r.client.MCPRoutes(namespace).Delete(ctx, name, metav1.DeleteOptions{}))
}

func mcpRouteFromMySQL(route projection.MCPRoute) types.Resource[gatewayv1alpha1.MCPRouteSpec] {
	result := types.Resource[gatewayv1alpha1.MCPRouteSpec]{
		Namespace:  route.Namespace,
		Name:       route.Name,
		Version:    route.Version,
		CreateTime: route.CreatedAt,
	}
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
