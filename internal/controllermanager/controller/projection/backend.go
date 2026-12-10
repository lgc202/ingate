package projection

import (
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/lgc202/ingate/internal/pkg/projection/mysql"
	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
)

// NewBackend 创建 Backend 查询模型 Reconciler。
func NewBackend(apiClient client.Client, store *mysql.Store) *ProjectionReconciler[*gatewayv1alpha1.Backend, *gatewayv1alpha1.BackendList, mysql.Backend] {
	return newProjectionReconciler(
		apiClient, "backend-projection", &gatewayv1alpha1.Backend{}, &gatewayv1alpha1.BackendList{},
		backendToMySQL, store.UpsertBackend, store.DeleteBackend, store.ListBackendKeys,
	)
}

func backendToMySQL(backend *gatewayv1alpha1.Backend) mysql.Backend {
	var tls *mysql.BackendTLSSettings
	if backend.Spec.TLS != nil {
		tls = &mysql.BackendTLSSettings{
			SNI:                     backend.Spec.TLS.SNI,
			WellKnownCACertificates: backend.Spec.TLS.WellKnownCACertificates,
		}
	}

	endpoints := make([]mysql.BackendEndpoint, len(backend.Spec.Endpoints))
	for i, endpoint := range backend.Spec.Endpoints {
		endpoints[i] = mysql.BackendEndpoint{
			Address: endpoint.Address,
			Port:    uint16(endpoint.Port),
			Weight:  endpoint.Weight,
		}
	}

	return mysql.Backend{
		Namespace:   backend.Namespace,
		Name:        backend.Name,
		DisplayName: backend.Spec.DisplayName,
		Version:     backend.ResourceVersion,
		CreatedAt:   backend.CreationTimestamp.UTC(),
		Endpoints:   endpoints,
		TLS:         tls,
	}
}
