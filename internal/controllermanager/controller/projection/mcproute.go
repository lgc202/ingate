package projection

import (
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/lgc202/ingate/internal/pkg/projection/mysql"
	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
)

// NewMCPRoute 创建 MCPRoute 查询模型 Reconciler。
func NewMCPRoute(apiClient client.Client, store *mysql.Store) *ProjectionReconciler[*gatewayv1alpha1.MCPRoute, *gatewayv1alpha1.MCPRouteList, mysql.MCPRoute] {
	return newProjectionReconciler(
		apiClient, "mcproute-projection", &gatewayv1alpha1.MCPRoute{}, &gatewayv1alpha1.MCPRouteList{},
		mcpRouteToMySQL, store.UpsertMCPRoute, store.DeleteMCPRoute, store.ListMCPRouteKeys,
	)
}

// mcpRouteToMySQL 借用只在本次同步期间读取的工具列表。
func mcpRouteToMySQL(route *gatewayv1alpha1.MCPRoute) mysql.MCPRoute {
	result := mysql.MCPRoute{
		Namespace:   route.Namespace,
		Name:        route.Name,
		DisplayName: route.Spec.DisplayName,
		Path:        ptr.Deref(route.Spec.Path, "/mcp"),
		Version:     route.ResourceVersion,
		CreatedAt:   route.CreationTimestamp.UTC(),
	}

	for _, parent := range route.Spec.ParentRefs {
		result.Parents = append(result.Parents, mysql.MCPRouteParent{
			Name:        parent.Name,
			SectionName: parent.SectionName,
		})
	}

	for _, ref := range route.Spec.BackendRefs {
		result.BackendRefs = append(result.BackendRefs, mysql.MCPRouteBackendRef{
			Name:       ref.Name,
			ToolPrefix: ref.ToolPrefix,
			Tools:      ref.Tools,
		})
	}

	if auth := route.Spec.Authentication; auth != nil {
		result.Authentication = &mysql.MCPRouteAuthentication{Mode: string(auth.Mode)}
		for _, grant := range auth.Grants {
			result.Authentication.Grants = append(result.Authentication.Grants, mysql.MCPRouteGrant{
				ConsumerName: grant.ConsumerName,
				Tools:        grant.Tools,
			})
		}
	}

	return result
}
