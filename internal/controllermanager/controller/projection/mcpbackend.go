package projection

import (
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/lgc202/ingate/internal/pkg/projection/mysql"
	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
)

// NewMCPBackend 创建 MCPBackend 查询模型 Reconciler。
func NewMCPBackend(apiClient client.Client, store *mysql.Store) *ProjectionReconciler[*gatewayv1alpha1.MCPBackend, *gatewayv1alpha1.MCPBackendList, mysql.MCPBackend] {
	return newProjectionReconciler(
		apiClient, "mcpbackend-projection", &gatewayv1alpha1.MCPBackend{}, &gatewayv1alpha1.MCPBackendList{},
		mcpBackendToMySQL, store.UpsertMCPBackend, store.DeleteMCPBackend, store.ListMCPBackendKeys,
	)
}

func mcpBackendToMySQL(backend *gatewayv1alpha1.MCPBackend) mysql.MCPBackend {
	return mysql.MCPBackend{
		Namespace:      backend.Namespace,
		Name:           backend.Name,
		DisplayName:    backend.Spec.DisplayName,
		BackendName:    backend.Spec.BackendRef.Name,
		Path:           ptr.Deref(backend.Spec.Path, "/mcp"),
		SecurityPolicy: upstreamSecurityPolicyToMySQL(backend.Spec.SecurityPolicy),
		Version:        backend.ResourceVersion,
		CreatedAt:      backend.CreationTimestamp.UTC(),
	}
}
