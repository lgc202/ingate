package projection

import (
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/lgc202/ingate/internal/pkg/projection/mysql"
	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
)

// NewGateway 创建 Gateway 查询模型 Reconciler。
func NewGateway(apiClient client.Client, store *mysql.Store) *ProjectionReconciler[*gatewayv1alpha1.Gateway, *gatewayv1alpha1.GatewayList, mysql.Gateway] {
	return newProjectionReconciler(
		apiClient, "gateway-projection", &gatewayv1alpha1.Gateway{}, &gatewayv1alpha1.GatewayList{},
		gatewayToMySQL, store.UpsertGateway, store.DeleteGateway, store.ListGatewayKeys,
	)
}

func gatewayToMySQL(gateway *gatewayv1alpha1.Gateway) mysql.Gateway {
	listeners := make([]mysql.GatewayListener, len(gateway.Spec.Listeners))
	for i, listener := range gateway.Spec.Listeners {
		listeners[i] = mysql.GatewayListener{
			Name:     listener.Name,
			Protocol: string(listener.Protocol),
			Port:     uint16(listener.Port),
			Hostname: listener.Hostname,
		}
		if listener.TLS != nil && len(listener.TLS.CertificateRefs) == 1 {
			listeners[i].CertificateName = listener.TLS.CertificateRefs[0].Name
		}
	}

	return mysql.Gateway{
		Namespace:   gateway.Namespace,
		Name:        gateway.Name,
		DisplayName: gateway.Spec.DisplayName,
		Version:     gateway.ResourceVersion,
		CreatedAt:   gateway.CreationTimestamp.UTC(),
		Listeners:   listeners,
	}
}
