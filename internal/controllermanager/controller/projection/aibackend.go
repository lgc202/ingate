package projection

import (
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/lgc202/ingate/internal/pkg/projection/mysql"
	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
)

// NewAIBackend 创建 AIBackend 查询模型 Reconciler。
func NewAIBackend(apiClient client.Client, store *mysql.Store) *ProjectionReconciler[*gatewayv1alpha1.AIBackend, *gatewayv1alpha1.AIBackendList, mysql.AIBackend] {
	return newProjectionReconciler(
		apiClient, "aibackend-projection", &gatewayv1alpha1.AIBackend{}, &gatewayv1alpha1.AIBackendList{},
		aiBackendToMySQL, store.UpsertAIBackend, store.DeleteAIBackend, store.ListAIBackendKeys,
	)
}

func aiBackendToMySQL(backend *gatewayv1alpha1.AIBackend) mysql.AIBackend {
	return mysql.AIBackend{
		Namespace:      backend.Namespace,
		Name:           backend.Name,
		DisplayName:    backend.Spec.DisplayName,
		BackendName:    backend.Spec.BackendRef.Name,
		SchemaName:     string(backend.Spec.Schema.Name),
		SchemaPrefix:   backend.Spec.Schema.Prefix,
		SecurityPolicy: upstreamSecurityPolicyToMySQL(backend.Spec.SecurityPolicy),
		Version:        backend.ResourceVersion,
		CreatedAt:      backend.CreationTimestamp.UTC(),
	}
}
