package repository

import (
	"context"
	"errors"
	"fmt"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/utils/ptr"

	"github.com/lgc202/ingate/internal/pkg/projection/mysql"
	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
	gatewayclient "github.com/lgc202/ingate/pkg/generated/clientset/versioned/typed/gateway/v1alpha1"
)

// MCPBackend 将写入交给 API Server，将查询交给 MySQL 投影。
type MCPBackend struct {
	client gatewayclient.MCPBackendsGetter
	store  *mysql.Store
}

// MCPBackendInfo 保存管理查询及创建、更新响应所需的 MCP 服务信息，不表示完整的 Kubernetes 资源。
type MCPBackendInfo struct {
	UpstreamBackend

	Namespace   string
	DisplayName string
	Path        string
	CreateTime  time.Time
	Version     string
}

// MCPBackendPage 保存一页产品查询视图及应用相同筛选条件的总数。
type MCPBackendPage struct {
	Items      []MCPBackendInfo
	TotalCount int64
}

// NewMCPBackend 创建 MCPBackend Repository。
func NewMCPBackend(client gatewayclient.MCPBackendsGetter, store *mysql.Store) *MCPBackend {
	return &MCPBackend{client: client, store: store}
}

// Create 创建 MCPBackend，并返回 API Server 保存后的业务状态。
func (r *MCPBackend) Create(
	ctx context.Context,
	backend *gatewayv1alpha1.MCPBackend,
) (MCPBackendInfo, error) {
	created, err := r.client.MCPBackends(backend.Namespace).Create(ctx, backend.DeepCopy(), metav1.CreateOptions{})
	if err != nil {
		return MCPBackendInfo{}, translateResourceError(err)
	}

	return mcpBackendFromAPI(created), nil
}

// Get 从 MySQL 查询模型读取指定 MCPBackend。
func (r *MCPBackend) Get(
	ctx context.Context,
	namespace, name string,
) (MCPBackendInfo, error) {
	backend, err := r.store.GetMCPBackend(ctx, namespace, name)
	if err != nil {
		if errors.Is(err, mysql.ErrNotFound) {
			return MCPBackendInfo{}, fmt.Errorf("%w: %w", ErrNotFound, err)
		}

		return MCPBackendInfo{}, err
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
) (MCPBackendPage, error) {
	result, err := r.store.ListMCPBackends(ctx, mysql.ResourceListParams{
		Namespace:   params.Namespace,
		PageSize:    params.PageSize,
		PageNum:     params.PageNum,
		DisplayName: params.DisplayName,
	})
	if err != nil {
		return MCPBackendPage{}, err
	}

	backends := make([]MCPBackendInfo, len(result.Items))
	for i, backend := range result.Items {
		backends[i] = mcpBackendFromMySQL(backend)
	}

	return MCPBackendPage{Items: backends, TotalCount: result.TotalCount}, nil
}

// Update 使用 API Server 当前对象核对版本，并替换 MCPBackend 的可编辑配置。
func (r *MCPBackend) Update(
	ctx context.Context,
	backend *gatewayv1alpha1.MCPBackend,
) (MCPBackendInfo, error) {
	current, err := r.client.MCPBackends(backend.Namespace).Get(ctx, backend.Name, metav1.GetOptions{})
	if err != nil {
		return MCPBackendInfo{}, translateResourceError(err)
	}

	if current.ResourceVersion != backend.ResourceVersion {
		return MCPBackendInfo{}, ErrConflict
	}

	current.Spec = backend.DeepCopy().Spec
	updated, err := r.client.MCPBackends(backend.Namespace).Update(ctx, current, metav1.UpdateOptions{})
	if err != nil {
		return MCPBackendInfo{}, translateResourceError(err)
	}

	return mcpBackendFromAPI(updated), nil
}

// Delete 删除指定 MCPBackend。
func (r *MCPBackend) Delete(ctx context.Context, namespace, name string) error {
	return translateResourceError(r.client.MCPBackends(namespace).Delete(ctx, name, metav1.DeleteOptions{}))
}

func mcpBackendFromAPI(backend *gatewayv1alpha1.MCPBackend) MCPBackendInfo {
	spec := backend.Spec

	return MCPBackendInfo{
		UpstreamBackend: UpstreamBackend{
			Name:           backend.Name,
			BackendRef:     spec.BackendRef,
			SecurityPolicy: spec.SecurityPolicy.DeepCopy(),
		},
		Namespace:   backend.Namespace,
		DisplayName: spec.DisplayName,
		Path:        ptr.Deref(spec.Path, "/mcp"),
		CreateTime:  backend.CreationTimestamp.Time,
		Version:     backend.ResourceVersion,
	}
}

func mcpBackendFromMySQL(backend mysql.MCPBackend) MCPBackendInfo {
	return MCPBackendInfo{
		UpstreamBackend: UpstreamBackend{
			Name:           backend.Name,
			BackendRef:     gatewayv1alpha1.BackendReference{Name: backend.BackendName},
			SecurityPolicy: upstreamSecurityPolicyFromMySQL(backend.SecurityPolicy),
		},
		Namespace:   backend.Namespace,
		DisplayName: backend.DisplayName,
		Path:        backend.Path,
		CreateTime:  backend.CreatedAt,
		Version:     backend.Version,
	}
}
