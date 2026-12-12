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

// BackendInfo 保存管理查询及创建、更新响应所需的后端信息，不表示完整的 Kubernetes 资源。
type BackendInfo = Resource[gatewayv1alpha1.BackendSpec]

// Backend 将写入交给 API Server，将查询交给 MySQL 投影。
type Backend struct {
	client gatewayclient.BackendsGetter
	store  *mysql.Store
}

// NewBackend 创建 Backend Repository。
func NewBackend(client gatewayclient.BackendsGetter, store *mysql.Store) *Backend {
	return &Backend{client: client, store: store}
}

// Create 创建 Backend，并返回 API Server 保存后的业务状态。
func (r *Backend) Create(
	ctx context.Context,
	namespace, name string,
	spec gatewayv1alpha1.BackendSpec,
) (Resource[gatewayv1alpha1.BackendSpec], error) {
	created, err := r.client.Backends(namespace).Create(ctx, &gatewayv1alpha1.Backend{
		ObjectMeta: metav1.ObjectMeta{Namespace: namespace, Name: name},
		Spec:       *spec.DeepCopy(),
	}, metav1.CreateOptions{})
	if err != nil {
		return Resource[gatewayv1alpha1.BackendSpec]{}, translateResourceError(err)
	}

	return backendFromAPI(created), nil
}

// Get 从 MySQL 查询模型读取指定 Backend。
func (r *Backend) Get(
	ctx context.Context,
	namespace, name string,
) (Resource[gatewayv1alpha1.BackendSpec], error) {
	backend, err := r.store.GetBackend(ctx, namespace, name)
	if err != nil {
		if errors.Is(err, mysql.ErrNotFound) {
			return Resource[gatewayv1alpha1.BackendSpec]{}, fmt.Errorf("%w: %w", ErrNotFound, err)
		}

		return Resource[gatewayv1alpha1.BackendSpec]{}, err
	}

	return backendFromMySQL(backend), nil
}

// GetFromAPI 读取 API Server 当前保存的网络后端，用于实时探测。
func (r *Backend) GetFromAPI(ctx context.Context, namespace, name string) (*gatewayv1alpha1.Backend, error) {
	backend, err := r.client.Backends(namespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return nil, translateResourceError(err)
	}

	return backend, nil
}

// List 从 MySQL 查询模型按页码读取 Backend。
func (r *Backend) List(
	ctx context.Context,
	params ResourceListParams,
) (Page[Resource[gatewayv1alpha1.BackendSpec]], error) {
	result, err := r.store.ListBackends(ctx, mysql.ResourceListParams{
		Namespace:   params.Namespace,
		PageSize:    params.PageSize,
		PageNum:     params.PageNum,
		DisplayName: params.DisplayName,
	})
	if err != nil {
		return Page[Resource[gatewayv1alpha1.BackendSpec]]{}, err
	}

	backends := make([]Resource[gatewayv1alpha1.BackendSpec], len(result.Items))
	for i, backend := range result.Items {
		backends[i] = backendFromMySQL(backend)
	}

	return Page[Resource[gatewayv1alpha1.BackendSpec]]{Items: backends, TotalCount: result.TotalCount}, nil
}

// GetByNames 从 MySQL 查询模型按名称批量读取指定命名空间的 Backend。
func (r *Backend) GetByNames(
	ctx context.Context,
	namespace string,
	names []string,
) (map[string]BackendInfo, error) {
	items, err := r.store.GetBackendsByNames(ctx, namespace, names)
	if err != nil {
		return nil, err
	}

	result := make(map[string]BackendInfo, len(items))
	for name, item := range items {
		result[name] = backendFromMySQL(item)
	}

	return result, nil
}

// Update 使用 API Server 当前对象核对版本，并替换 Backend 的可编辑配置。
func (r *Backend) Update(
	ctx context.Context,
	namespace, name, version string,
	spec gatewayv1alpha1.BackendSpec,
) (Resource[gatewayv1alpha1.BackendSpec], error) {
	current, err := r.client.Backends(namespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return Resource[gatewayv1alpha1.BackendSpec]{}, translateResourceError(err)
	}

	if current.ResourceVersion != version {
		return Resource[gatewayv1alpha1.BackendSpec]{}, ErrConflict
	}

	current.Spec = *spec.DeepCopy()
	updated, err := r.client.Backends(namespace).Update(ctx, current, metav1.UpdateOptions{})
	if err != nil {
		return Resource[gatewayv1alpha1.BackendSpec]{}, translateResourceError(err)
	}

	return backendFromAPI(updated), nil
}

// Delete 删除指定 Backend。
func (r *Backend) Delete(ctx context.Context, namespace, name string) error {
	return translateResourceError(r.client.Backends(namespace).Delete(ctx, name, metav1.DeleteOptions{}))
}

func backendFromAPI(backend *gatewayv1alpha1.Backend) Resource[gatewayv1alpha1.BackendSpec] {
	spec := backend.DeepCopy().Spec

	return Resource[gatewayv1alpha1.BackendSpec]{Namespace: backend.Namespace, Name: backend.Name, Version: backend.ResourceVersion, CreateTime: backend.CreationTimestamp.Time, Spec: spec}
}

func backendFromMySQL(backend mysql.Backend) Resource[gatewayv1alpha1.BackendSpec] {
	var tls *gatewayv1alpha1.BackendTLSSettings
	if backend.TLS != nil {
		tls = &gatewayv1alpha1.BackendTLSSettings{
			SNI:                     backend.TLS.SNI,
			WellKnownCACertificates: backend.TLS.WellKnownCACertificates,
		}
	}

	endpoints := make([]gatewayv1alpha1.Endpoint, len(backend.Endpoints))
	for i, endpoint := range backend.Endpoints {
		endpoints[i] = gatewayv1alpha1.Endpoint{
			Address: endpoint.Address,
			Port:    int32(endpoint.Port),
			Weight:  endpoint.Weight,
		}
	}

	return Resource[gatewayv1alpha1.BackendSpec]{Namespace: backend.Namespace, Name: backend.Name, Version: backend.Version, CreateTime: backend.CreatedAt, Spec: gatewayv1alpha1.BackendSpec{DisplayName: backend.DisplayName, Endpoints: endpoints, TLS: tls}}
}
