package repository

import (
	"context"
	"errors"
	"fmt"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/utils/ptr"

	"github.com/lgc202/ingate/internal/adminapi/repository/mcp"
	"github.com/lgc202/ingate/internal/pkg/projection/mysql"
	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
	gatewayclient "github.com/lgc202/ingate/pkg/generated/clientset/versioned/typed/gateway/v1alpha1"
)

// MCPBackend 将写入交给 API Server，将查询交给 MySQL 投影。
type MCPBackend struct {
	client gatewayclient.MCPBackendsGetter
	store  *mysql.Store
}

// MCPBackendInfo 保存 MCP 服务及可选的上游摘要。
type MCPBackendInfo struct {
	Resource[gatewayv1alpha1.MCPBackendSpec]
	Backend           *BackendInfo
	CredentialSummary *UpstreamCredentialSummary
}

// NewMCPBackend 创建 MCPBackend Repository。
func NewMCPBackend(client gatewayclient.MCPBackendsGetter, store *mysql.Store) *MCPBackend {
	return &MCPBackend{client: client, store: store}
}

// DiscoverMCPTools 通过 Backend 的首个端点读取 MCP 工具目录。调用方须先确认存在端点。
func DiscoverMCPTools(
	ctx context.Context,
	backend *gatewayv1alpha1.Backend,
	path, authHeader, authValue string,
) ([]string, error) {
	return mcp.DiscoverTools(ctx, backend.Spec.Endpoints[0], backend.Spec.TLS, path, authHeader, authValue)
}

// Create 创建 MCPBackend，并返回 API Server 保存后的业务状态。
func (r *MCPBackend) Create(
	ctx context.Context,
	namespace, name string,
	spec gatewayv1alpha1.MCPBackendSpec,
) (Resource[gatewayv1alpha1.MCPBackendSpec], error) {
	created, err := r.client.MCPBackends(namespace).Create(ctx, &gatewayv1alpha1.MCPBackend{
		ObjectMeta: metav1.ObjectMeta{Namespace: namespace, Name: name},
		Spec:       *spec.DeepCopy(),
	}, metav1.CreateOptions{})
	if err != nil {
		return Resource[gatewayv1alpha1.MCPBackendSpec]{}, translateResourceError(err)
	}

	return mcpBackendFromAPI(created), nil
}

// Get 从 MySQL 查询模型读取指定 MCPBackend。
func (r *MCPBackend) Get(
	ctx context.Context,
	namespace, name string,
) (Resource[gatewayv1alpha1.MCPBackendSpec], error) {
	backend, err := r.store.GetMCPBackend(ctx, namespace, name)
	if err != nil {
		if errors.Is(err, mysql.ErrNotFound) {
			return Resource[gatewayv1alpha1.MCPBackendSpec]{}, fmt.Errorf("%w: %w", ErrNotFound, err)
		}

		return Resource[gatewayv1alpha1.MCPBackendSpec]{}, err
	}

	return mcpBackendFromMySQL(backend), nil
}

// GetFromAPI 读取 API Server 当前配置和上游引用解析状态。
func (r *MCPBackend) GetFromAPI(ctx context.Context, namespace, name string) (*gatewayv1alpha1.MCPBackend, error) {
	backend, err := r.client.MCPBackends(namespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return nil, translateResourceError(err)
	}

	return backend, nil
}

// GetObservation 读取单个后端的权威凭据解析状态。
func (r *MCPBackend) GetObservation(ctx context.Context, namespace, name string) (UpstreamObservation, error) {
	item, err := r.GetFromAPI(ctx, namespace, name)
	if err != nil {
		return UpstreamObservation{}, err
	}

	return UpstreamObservation{Policy: item.Spec.SecurityPolicy, Generation: item.Generation, Conditions: item.Status.Conditions}, nil
}

// ListObservations 批量读取同一空间内后端的权威凭据解析状态。
func (r *MCPBackend) ListObservations(ctx context.Context, namespace string) (map[string]UpstreamObservation, error) {
	list, err := r.client.MCPBackends(namespace).List(ctx, metav1.ListOptions{})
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

// List 从 MySQL 查询模型按页码读取 MCPBackend。
func (r *MCPBackend) List(
	ctx context.Context,
	params ResourceListParams,
) (Page[Resource[gatewayv1alpha1.MCPBackendSpec]], error) {
	result, err := r.store.ListMCPBackends(ctx, mysql.ResourceListParams{
		Namespace:   params.Namespace,
		PageSize:    params.PageSize,
		PageNum:     params.PageNum,
		DisplayName: params.DisplayName,
	})
	if err != nil {
		return Page[Resource[gatewayv1alpha1.MCPBackendSpec]]{}, err
	}

	backends := make([]Resource[gatewayv1alpha1.MCPBackendSpec], len(result.Items))
	for i, backend := range result.Items {
		backends[i] = mcpBackendFromMySQL(backend)
	}

	return Page[Resource[gatewayv1alpha1.MCPBackendSpec]]{Items: backends, TotalCount: result.TotalCount}, nil
}

// Update 使用 API Server 当前对象核对版本，并替换 MCPBackend 的可编辑配置。
func (r *MCPBackend) Update(
	ctx context.Context,
	namespace, name, version string,
	spec gatewayv1alpha1.MCPBackendSpec,
) (Resource[gatewayv1alpha1.MCPBackendSpec], error) {
	current, err := r.client.MCPBackends(namespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return Resource[gatewayv1alpha1.MCPBackendSpec]{}, translateResourceError(err)
	}

	if current.ResourceVersion != version {
		return Resource[gatewayv1alpha1.MCPBackendSpec]{}, ErrConflict
	}

	current.Spec = *spec.DeepCopy()
	updated, err := r.client.MCPBackends(namespace).Update(ctx, current, metav1.UpdateOptions{})
	if err != nil {
		return Resource[gatewayv1alpha1.MCPBackendSpec]{}, translateResourceError(err)
	}

	return mcpBackendFromAPI(updated), nil
}

// Delete 删除指定 MCPBackend。
func (r *MCPBackend) Delete(ctx context.Context, namespace, name string) error {
	return translateResourceError(r.client.MCPBackends(namespace).Delete(ctx, name, metav1.DeleteOptions{}))
}

func mcpBackendFromAPI(backend *gatewayv1alpha1.MCPBackend) Resource[gatewayv1alpha1.MCPBackendSpec] {
	return Resource[gatewayv1alpha1.MCPBackendSpec]{
		Namespace:   backend.Namespace,
		Name:        backend.Name,
		Version:     backend.ResourceVersion,
		CreateTime:  backend.CreationTimestamp.Time,
		UID:         backend.UID,
		Terminating: !backend.DeletionTimestamp.IsZero(),
		Spec:        *backend.DeepCopy().Spec.DeepCopy(),
	}
}

func mcpBackendFromMySQL(backend mysql.MCPBackend) Resource[gatewayv1alpha1.MCPBackendSpec] {
	return Resource[gatewayv1alpha1.MCPBackendSpec]{
		Namespace:  backend.Namespace,
		Name:       backend.Name,
		Version:    backend.Version,
		CreateTime: backend.CreatedAt,
		Spec: gatewayv1alpha1.MCPBackendSpec{
			DisplayName:    backend.DisplayName,
			BackendRef:     gatewayv1alpha1.BackendReference{Name: backend.BackendName},
			Path:           ptr.To(backend.Path),
			SecurityPolicy: upstreamSecurityPolicyFromMySQL(backend.SecurityPolicy),
		},
	}
}
