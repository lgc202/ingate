package store

import (
	"context"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/lgc202/ingate/internal/adminapi/errno"
	"github.com/lgc202/ingate/internal/adminapi/types"
	"github.com/lgc202/ingate/internal/pkg/projection"
	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
	gatewayclient "github.com/lgc202/ingate/pkg/generated/clientset/versioned/typed/gateway/v1alpha1"
)

// Gateway 负责 Gateway 资源的写入（API Server）与投影读取（MySQL）。
type Gateway struct {
	client    gatewayclient.GatewaysGetter
	projected *projection.Store
}

// NewGateways 创建 Gateway 存储门面。
func NewGateways(client gatewayclient.GatewaysGetter, projected *projection.Store) *Gateway {
	return &Gateway{client: client, projected: projected}
}

// Create 在 API Server 创建 Gateway 并返回服务端保存后的状态。
func (g *Gateway) Create(ctx context.Context, namespace, name string, spec gatewayv1alpha1.GatewaySpec) (types.Resource[gatewayv1alpha1.GatewaySpec], error) {
	item := &gatewayv1alpha1.Gateway{
		ObjectMeta: metav1.ObjectMeta{Namespace: namespace, Name: name},
		Spec:       *spec.DeepCopy(),
	}

	created, err := g.client.Gateways(namespace).Create(ctx, item, metav1.CreateOptions{})
	if err != nil {
		return types.Resource[gatewayv1alpha1.GatewaySpec]{}, translateK8sError(err)
	}

	return resourceFromObject(created, *created.Spec.DeepCopy()), nil
}

// Get 从 MySQL 查询模型读取单个 Gateway。
func (g *Gateway) Get(ctx context.Context, namespace, name string) (types.Resource[gatewayv1alpha1.GatewaySpec], error) {
	row, err := g.projected.GetGateway(ctx, namespace, name)
	if err != nil {
		return types.Resource[gatewayv1alpha1.GatewaySpec]{}, translateProjectedError(err)
	}

	return gatewayFromMySQL(row), nil
}

// List 从 MySQL 查询模型分页列出 Gateway。
func (g *Gateway) List(ctx context.Context, params types.ListParams) (types.Page[types.Resource[gatewayv1alpha1.GatewaySpec]], error) {
	result, err := g.projected.ListGateways(ctx, toMySQLListParams(params))
	if err != nil {
		return types.Page[types.Resource[gatewayv1alpha1.GatewaySpec]]{}, err
	}

	items := make([]types.Resource[gatewayv1alpha1.GatewaySpec], len(result.Items))
	for i, row := range result.Items {
		items[i] = gatewayFromMySQL(row)
	}

	return types.Page[types.Resource[gatewayv1alpha1.GatewaySpec]]{Items: items, TotalCount: result.TotalCount}, nil
}

// Update 核对当前版本并在 API Server 完整替换 Gateway Spec。
func (g *Gateway) Update(ctx context.Context, namespace, name, version string, spec gatewayv1alpha1.GatewaySpec) (types.Resource[gatewayv1alpha1.GatewaySpec], error) {
	current, err := g.client.Gateways(namespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return types.Resource[gatewayv1alpha1.GatewaySpec]{}, translateK8sError(err)
	}

	if current.ResourceVersion != version {
		return types.Resource[gatewayv1alpha1.GatewaySpec]{}, errno.ErrConflict
	}

	next := current.DeepCopy()
	next.Spec = *spec.DeepCopy()

	updated, err := g.client.Gateways(namespace).Update(ctx, next, metav1.UpdateOptions{})
	if err != nil {
		return types.Resource[gatewayv1alpha1.GatewaySpec]{}, translateK8sError(err)
	}

	return resourceFromObject(updated, *updated.Spec.DeepCopy()), nil
}

// Delete 从 API Server 删除指定 Gateway。
func (g *Gateway) Delete(ctx context.Context, namespace, name string) error {
	return translateK8sError(g.client.Gateways(namespace).Delete(ctx, name, metav1.DeleteOptions{}))
}

func gatewayFromMySQL(gateway projection.Gateway) types.Resource[gatewayv1alpha1.GatewaySpec] {
	listeners := make([]gatewayv1alpha1.Listener, len(gateway.Listeners))
	for i, listener := range gateway.Listeners {
		listeners[i] = gatewayv1alpha1.Listener{
			Name:     listener.Name,
			Protocol: gatewayv1alpha1.Protocol(listener.Protocol),
			Port:     int32(listener.Port),
			Hostname: listener.Hostname,
		}
		if listener.CertificateName != "" {
			listeners[i].TLS = &gatewayv1alpha1.ListenerTLSConfig{
				CertificateRefs: []gatewayv1alpha1.SecretObjectReference{{Name: listener.CertificateName}},
			}
		}
	}

	return types.Resource[gatewayv1alpha1.GatewaySpec]{
		Namespace:  gateway.Namespace,
		Name:       gateway.Name,
		Version:    gateway.Version,
		CreateTime: gateway.CreatedAt,
		Spec:       gatewayv1alpha1.GatewaySpec{DisplayName: gateway.DisplayName, Listeners: listeners},
	}
}
