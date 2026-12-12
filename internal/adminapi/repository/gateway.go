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

// Gateway 将写入交给 API Server，将查询交给 MySQL 投影。
type Gateway struct {
	client gatewayclient.GatewaysGetter
	store  *mysql.Store
}

// ResourceListParams 保存网关或后端列表的分页与展示名称包含匹配条件。
type ResourceListParams struct {
	Namespace   string
	PageSize    int32
	PageNum     int32
	DisplayName string
}

// WithDefaultPagination supplies the API default page when the caller omits it.
func (p ResourceListParams) WithDefaultPagination() ResourceListParams {
	if p.PageSize == 0 {
		p.PageSize = 50
	}

	if p.PageNum == 0 {
		p.PageNum = 1
	}

	return p
}

// NewGateway 创建 Gateway Repository。
func NewGateway(client gatewayclient.GatewaysGetter, store *mysql.Store) *Gateway {
	return &Gateway{client: client, store: store}
}

// Create 创建 Gateway，并返回 API Server 保存后的业务状态。
func (r *Gateway) Create(
	ctx context.Context,
	namespace, name string,
	spec gatewayv1alpha1.GatewaySpec,
) (Resource[gatewayv1alpha1.GatewaySpec], error) {
	created, err := r.client.Gateways(namespace).Create(ctx, &gatewayv1alpha1.Gateway{
		ObjectMeta: metav1.ObjectMeta{Namespace: namespace, Name: name},
		Spec:       *spec.DeepCopy(),
	}, metav1.CreateOptions{})
	if err != nil {
		return Resource[gatewayv1alpha1.GatewaySpec]{}, translateResourceError(err)
	}

	return gatewayFromAPI(created), nil
}

// Get 从 MySQL 查询模型读取指定 Gateway。
func (r *Gateway) Get(
	ctx context.Context,
	namespace, name string,
) (Resource[gatewayv1alpha1.GatewaySpec], error) {
	gateway, err := r.store.GetGateway(ctx, namespace, name)
	if err != nil {
		if errors.Is(err, mysql.ErrNotFound) {
			return Resource[gatewayv1alpha1.GatewaySpec]{}, fmt.Errorf("%w: %w", ErrNotFound, err)
		}

		return Resource[gatewayv1alpha1.GatewaySpec]{}, err
	}

	return gatewayFromMySQL(gateway), nil
}

// List 从 MySQL 查询模型按页码读取 Gateway。
func (r *Gateway) List(
	ctx context.Context,
	params ResourceListParams,
) (Page[Resource[gatewayv1alpha1.GatewaySpec]], error) {
	result, err := r.store.ListGateways(ctx, mysql.ResourceListParams{
		Namespace:   params.Namespace,
		PageSize:    params.PageSize,
		PageNum:     params.PageNum,
		DisplayName: params.DisplayName,
	})
	if err != nil {
		return Page[Resource[gatewayv1alpha1.GatewaySpec]]{}, err
	}

	gateways := make([]Resource[gatewayv1alpha1.GatewaySpec], len(result.Items))
	for i, gateway := range result.Items {
		gateways[i] = gatewayFromMySQL(gateway)
	}

	return Page[Resource[gatewayv1alpha1.GatewaySpec]]{Items: gateways, TotalCount: result.TotalCount}, nil
}

// Update 使用 API Server 当前对象核对版本，并替换 Gateway 的可编辑配置。
func (r *Gateway) Update(
	ctx context.Context,
	namespace, name, version string,
	spec gatewayv1alpha1.GatewaySpec,
) (Resource[gatewayv1alpha1.GatewaySpec], error) {
	current, err := r.client.Gateways(namespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return Resource[gatewayv1alpha1.GatewaySpec]{}, translateResourceError(err)
	}

	if current.ResourceVersion != version {
		return Resource[gatewayv1alpha1.GatewaySpec]{}, ErrConflict
	}

	current.Spec = *spec.DeepCopy()
	updated, err := r.client.Gateways(namespace).Update(ctx, current, metav1.UpdateOptions{})
	if err != nil {
		return Resource[gatewayv1alpha1.GatewaySpec]{}, translateResourceError(err)
	}

	return gatewayFromAPI(updated), nil
}

// Delete 删除指定 Gateway。
func (r *Gateway) Delete(ctx context.Context, namespace, name string) error {
	return translateResourceError(r.client.Gateways(namespace).Delete(ctx, name, metav1.DeleteOptions{}))
}

func gatewayFromAPI(gateway *gatewayv1alpha1.Gateway) Resource[gatewayv1alpha1.GatewaySpec] {
	spec := gateway.DeepCopy().Spec

	return Resource[gatewayv1alpha1.GatewaySpec]{Namespace: gateway.Namespace, Name: gateway.Name, Version: gateway.ResourceVersion, CreateTime: gateway.CreationTimestamp.Time, Spec: spec}
}

func gatewayFromMySQL(gateway mysql.Gateway) Resource[gatewayv1alpha1.GatewaySpec] {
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

	return Resource[gatewayv1alpha1.GatewaySpec]{Namespace: gateway.Namespace, Name: gateway.Name, Version: gateway.Version, CreateTime: gateway.CreatedAt, Spec: gatewayv1alpha1.GatewaySpec{DisplayName: gateway.DisplayName, Listeners: listeners}}
}
