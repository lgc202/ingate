package store

import (
	"context"
	"slices"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/utils/ptr"

	"github.com/lgc202/ingate/internal/adminapi/errno"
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

// NewMCPRoutes 创建 MCPRoute 存储门面。
func NewMCPRoutes(client gatewayclient.MCPRoutesGetter, pool postgres.Pool) *MCPRoute {
	var queries *dbgen.Queries
	if pool != nil {
		queries = dbgen.New(pool)
	}

	return &MCPRoute{client: client, pool: pool, queries: queries}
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
	gatewayFilter, err := postgres.GatewayFilter(params.GatewayName)
	if err != nil {
		return types.Page[types.Resource[gatewayv1alpha1.MCPRouteSpec]]{}, err
	}

	backendFilter, err := postgres.BackendRefFilter(params.BackendName)
	if err != nil {
		return types.Page[types.Resource[gatewayv1alpha1.MCPRouteSpec]]{}, err
	}

	displayName := postgres.LikePattern(params.DisplayName)
	limit, offset := postgres.PageBounds(params.PageSize, params.PageNum)

	var total int64
	var rows []dbgen.MCPRoute
	err = postgres.ReadOnlyTx(ctx, r.pool, func(q *dbgen.Queries) error {
		var err error
		total, err = q.CountMCPRoutes(ctx, dbgen.CountMCPRoutesParams{
			Namespace:     params.Namespace,
			DisplayName:   displayName,
			GatewayFilter: gatewayFilter,
			BackendFilter: backendFilter,
		})
		if err != nil {
			return err
		}

		rows, err = q.ListMCPRoutes(ctx, dbgen.ListMCPRoutesParams{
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
		return types.Page[types.Resource[gatewayv1alpha1.MCPRouteSpec]]{}, err
	}

	items := make([]types.Resource[gatewayv1alpha1.MCPRouteSpec], len(rows))
	for i, row := range rows {
		items[i] = mcpRouteFromDB(row)
	}

	return types.Page[types.Resource[gatewayv1alpha1.MCPRouteSpec]]{Items: items, TotalCount: total}, nil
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

func mcpRouteFromDB(route dbgen.MCPRoute) types.Resource[gatewayv1alpha1.MCPRouteSpec] {
	result := types.Resource[gatewayv1alpha1.MCPRouteSpec]{
		Namespace:  route.Namespace,
		Name:       route.Name,
		Version:    route.Version,
		CreateTime: route.CreatedAt,
	}
	result.Spec.DisplayName = route.DisplayName
	result.Spec.Path = ptr.To(route.Path)
	result.Spec.RateLimit = rateLimitFromDB(route.RateLimit)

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
