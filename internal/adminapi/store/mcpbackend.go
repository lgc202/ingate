package store

import (
	"context"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/utils/ptr"

	"github.com/lgc202/ingate/internal/adminapi/errno"
	"github.com/lgc202/ingate/internal/adminapi/types"
	"github.com/lgc202/ingate/internal/pkg/projection"
	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
	gatewayclient "github.com/lgc202/ingate/pkg/generated/clientset/versioned/typed/gateway/v1alpha1"
)

// MCPBackend 负责 MCPBackend 资源的读写、权威状态观察与实时探测读取。
type MCPBackend struct {
	client    gatewayclient.MCPBackendsGetter
	projected *projection.Store
}

// NewMCPBackends 创建 MCPBackend 存储门面。
func NewMCPBackends(client gatewayclient.MCPBackendsGetter, projected *projection.Store) *MCPBackend {
	return &MCPBackend{client: client, projected: projected}
}

// Create 在 API Server 创建 MCPBackend 并返回服务端保存后的状态。
func (b *MCPBackend) Create(ctx context.Context, namespace, name string, spec gatewayv1alpha1.MCPBackendSpec) (types.Resource[gatewayv1alpha1.MCPBackendSpec], error) {
	item := &gatewayv1alpha1.MCPBackend{
		ObjectMeta: metav1.ObjectMeta{Namespace: namespace, Name: name},
		Spec:       *spec.DeepCopy(),
	}

	created, err := b.client.MCPBackends(namespace).Create(ctx, item, metav1.CreateOptions{})
	if err != nil {
		return types.Resource[gatewayv1alpha1.MCPBackendSpec]{}, translateK8sError(err)
	}

	return resourceFromObject(created, *created.Spec.DeepCopy()), nil
}

// Get 从 MySQL 查询模型读取单个 MCPBackend。
func (b *MCPBackend) Get(ctx context.Context, namespace, name string) (types.Resource[gatewayv1alpha1.MCPBackendSpec], error) {
	row, err := b.projected.GetMCPBackend(ctx, namespace, name)
	if err != nil {
		return types.Resource[gatewayv1alpha1.MCPBackendSpec]{}, translateProjectedError(err)
	}

	return mcpBackendFromMySQL(row), nil
}

// List 从 MySQL 查询模型分页列出 MCPBackend。
func (b *MCPBackend) List(ctx context.Context, params types.ListParams) (types.Page[types.Resource[gatewayv1alpha1.MCPBackendSpec]], error) {
	result, err := b.projected.ListMCPBackends(ctx, toMySQLListParams(params))
	if err != nil {
		return types.Page[types.Resource[gatewayv1alpha1.MCPBackendSpec]]{}, err
	}

	items := make([]types.Resource[gatewayv1alpha1.MCPBackendSpec], len(result.Items))
	for i, row := range result.Items {
		items[i] = mcpBackendFromMySQL(row)
	}

	return types.Page[types.Resource[gatewayv1alpha1.MCPBackendSpec]]{Items: items, TotalCount: result.TotalCount}, nil
}

// Update 核对当前版本并在 API Server 完整替换 MCPBackend Spec。
func (b *MCPBackend) Update(ctx context.Context, namespace, name, version string, spec gatewayv1alpha1.MCPBackendSpec) (types.Resource[gatewayv1alpha1.MCPBackendSpec], error) {
	current, err := b.client.MCPBackends(namespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return types.Resource[gatewayv1alpha1.MCPBackendSpec]{}, translateK8sError(err)
	}

	if current.ResourceVersion != version {
		return types.Resource[gatewayv1alpha1.MCPBackendSpec]{}, errno.ErrConflict
	}

	next := current.DeepCopy()
	next.Spec = *spec.DeepCopy()

	updated, err := b.client.MCPBackends(namespace).Update(ctx, next, metav1.UpdateOptions{})
	if err != nil {
		return types.Resource[gatewayv1alpha1.MCPBackendSpec]{}, translateK8sError(err)
	}

	return resourceFromObject(updated, *updated.Spec.DeepCopy()), nil
}

// Delete 从 API Server 删除指定 MCPBackend。
func (b *MCPBackend) Delete(ctx context.Context, namespace, name string) error {
	return translateK8sError(b.client.MCPBackends(namespace).Delete(ctx, name, metav1.DeleteOptions{}))
}

// GetFromAPI 读取 API Server 当前配置和上游引用解析状态。
func (b *MCPBackend) GetFromAPI(ctx context.Context, namespace, name string) (*gatewayv1alpha1.MCPBackend, error) {
	item, err := b.client.MCPBackends(namespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return nil, translateK8sError(err)
	}

	return item, nil
}

// GetObservation 读取单个 MCP 服务的权威凭据解析状态。
func (b *MCPBackend) GetObservation(ctx context.Context, namespace, name string) (UpstreamObservation, error) {
	item, err := b.GetFromAPI(ctx, namespace, name)
	if err != nil {
		return UpstreamObservation{}, err
	}

	return UpstreamObservation{Policy: item.Spec.SecurityPolicy, Generation: item.Generation, Conditions: item.Status.Conditions}, nil
}

// ListObservations 批量读取同一空间内 MCP 服务的权威凭据解析状态。
func (b *MCPBackend) ListObservations(ctx context.Context, namespace string) (map[string]UpstreamObservation, error) {
	list, err := b.client.MCPBackends(namespace).List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, translateK8sError(err)
	}

	result := make(map[string]UpstreamObservation, len(list.Items))
	for _, item := range list.Items {
		result[item.Name] = UpstreamObservation{
			Policy:     item.Spec.SecurityPolicy,
			Generation: item.Generation,
			Conditions: item.Status.Conditions,
		}
	}

	return result, nil
}

func mcpBackendFromMySQL(backend projection.MCPBackend) types.Resource[gatewayv1alpha1.MCPBackendSpec] {
	return types.Resource[gatewayv1alpha1.MCPBackendSpec]{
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
