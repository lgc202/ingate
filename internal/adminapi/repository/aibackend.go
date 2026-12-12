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

// AIBackend 将写入交给 API Server，将查询交给 MySQL 投影。
type AIBackend struct {
	client gatewayclient.AIBackendsGetter
	store  *mysql.Store
}

// AIBackendInfo 保存模型服务及可选的上游摘要。
type AIBackendInfo struct {
	Resource[gatewayv1alpha1.AIBackendSpec]
	Backend           *BackendInfo
	CredentialSummary *UpstreamCredentialSummary
}

// NewAIBackend 创建 AIBackend Repository。
func NewAIBackend(client gatewayclient.AIBackendsGetter, store *mysql.Store) *AIBackend {
	return &AIBackend{client: client, store: store}
}

// Create 创建 AIBackend，并返回 API Server 保存后的业务状态。
func (r *AIBackend) Create(
	ctx context.Context,
	namespace, name string,
	spec gatewayv1alpha1.AIBackendSpec,
) (Resource[gatewayv1alpha1.AIBackendSpec], error) {
	created, err := r.client.AIBackends(namespace).Create(ctx, &gatewayv1alpha1.AIBackend{
		ObjectMeta: metav1.ObjectMeta{Namespace: namespace, Name: name},
		Spec:       *spec.DeepCopy(),
	}, metav1.CreateOptions{})
	if err != nil {
		return Resource[gatewayv1alpha1.AIBackendSpec]{}, translateResourceError(err)
	}

	return aiBackendFromAPI(created), nil
}

// Get 从 MySQL 查询模型读取指定 AIBackend。
func (r *AIBackend) Get(
	ctx context.Context,
	namespace, name string,
) (Resource[gatewayv1alpha1.AIBackendSpec], error) {
	backend, err := r.store.GetAIBackend(ctx, namespace, name)
	if err != nil {
		if errors.Is(err, mysql.ErrNotFound) {
			return Resource[gatewayv1alpha1.AIBackendSpec]{}, fmt.Errorf("%w: %w", ErrNotFound, err)
		}

		return Resource[gatewayv1alpha1.AIBackendSpec]{}, err
	}

	return aiBackendFromMySQL(backend), nil
}

// GetFromAPI 读取 API Server 当前配置和上游引用解析状态。
func (r *AIBackend) GetFromAPI(ctx context.Context, namespace, name string) (*gatewayv1alpha1.AIBackend, error) {
	backend, err := r.client.AIBackends(namespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return nil, translateResourceError(err)
	}

	return backend, nil
}

// GetObservation 读取单个后端的权威凭据解析状态。
func (r *AIBackend) GetObservation(ctx context.Context, namespace, name string) (UpstreamObservation, error) {
	item, err := r.GetFromAPI(ctx, namespace, name)
	if err != nil {
		return UpstreamObservation{}, err
	}

	return UpstreamObservation{Policy: item.Spec.SecurityPolicy, Generation: item.Generation, Conditions: item.Status.Conditions}, nil
}

// ListObservations 批量读取同一空间内后端的权威凭据解析状态。
func (r *AIBackend) ListObservations(ctx context.Context, namespace string) (map[string]UpstreamObservation, error) {
	list, err := r.client.AIBackends(namespace).List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, translateResourceError(err)
	}

	result := make(map[string]UpstreamObservation, len(list.Items))
	for _, item := range list.Items {
		result[item.Name] = UpstreamObservation{
			Policy: item.Spec.SecurityPolicy, Generation: item.Generation, Conditions: item.Status.Conditions,
		}
	}

	return result, nil
}

// List 从 MySQL 查询模型按页码读取 AIBackend。
func (r *AIBackend) List(
	ctx context.Context,
	params ResourceListParams,
) (Page[Resource[gatewayv1alpha1.AIBackendSpec]], error) {
	result, err := r.store.ListAIBackends(ctx, mysql.ResourceListParams{
		Namespace:   params.Namespace,
		PageSize:    params.PageSize,
		PageNum:     params.PageNum,
		DisplayName: params.DisplayName,
	})
	if err != nil {
		return Page[Resource[gatewayv1alpha1.AIBackendSpec]]{}, err
	}

	backends := make([]Resource[gatewayv1alpha1.AIBackendSpec], len(result.Items))
	for i, backend := range result.Items {
		backends[i] = aiBackendFromMySQL(backend)
	}

	return Page[Resource[gatewayv1alpha1.AIBackendSpec]]{Items: backends, TotalCount: result.TotalCount}, nil
}

// Update 使用 API Server 当前对象核对版本，并替换 AIBackend 的可编辑配置。
func (r *AIBackend) Update(
	ctx context.Context,
	namespace, name, version string,
	spec gatewayv1alpha1.AIBackendSpec,
) (Resource[gatewayv1alpha1.AIBackendSpec], error) {
	current, err := r.client.AIBackends(namespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return Resource[gatewayv1alpha1.AIBackendSpec]{}, translateResourceError(err)
	}

	if current.ResourceVersion != version {
		return Resource[gatewayv1alpha1.AIBackendSpec]{}, ErrConflict
	}

	current.Spec = *spec.DeepCopy()
	updated, err := r.client.AIBackends(namespace).Update(ctx, current, metav1.UpdateOptions{})
	if err != nil {
		return Resource[gatewayv1alpha1.AIBackendSpec]{}, translateResourceError(err)
	}

	return aiBackendFromAPI(updated), nil
}

// Delete 删除指定 AIBackend。
func (r *AIBackend) Delete(ctx context.Context, namespace, name string) error {
	return translateResourceError(r.client.AIBackends(namespace).Delete(ctx, name, metav1.DeleteOptions{}))
}

func aiBackendFromAPI(backend *gatewayv1alpha1.AIBackend) Resource[gatewayv1alpha1.AIBackendSpec] {
	return Resource[gatewayv1alpha1.AIBackendSpec]{
		Namespace:   backend.Namespace,
		Name:        backend.Name,
		Version:     backend.ResourceVersion,
		CreateTime:  backend.CreationTimestamp.Time,
		UID:         backend.UID,
		Terminating: !backend.DeletionTimestamp.IsZero(),
		Spec:        *backend.DeepCopy().Spec.DeepCopy(),
	}
}

func aiBackendFromMySQL(backend mysql.AIBackend) Resource[gatewayv1alpha1.AIBackendSpec] {
	return Resource[gatewayv1alpha1.AIBackendSpec]{
		Namespace:  backend.Namespace,
		Name:       backend.Name,
		Version:    backend.Version,
		CreateTime: backend.CreatedAt,
		Spec: gatewayv1alpha1.AIBackendSpec{
			DisplayName: backend.DisplayName,
			BackendRef:  gatewayv1alpha1.BackendReference{Name: backend.BackendName},
			Schema: gatewayv1alpha1.APISchema{
				Name: gatewayv1alpha1.APISchemaName(backend.SchemaName), Prefix: backend.SchemaPrefix,
			},
			SecurityPolicy: upstreamSecurityPolicyFromMySQL(backend.SecurityPolicy),
		},
	}
}
