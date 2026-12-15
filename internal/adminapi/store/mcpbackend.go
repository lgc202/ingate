package store

import (
	"context"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/lgc202/ingate/internal/adminapi/types"
	"github.com/lgc202/ingate/internal/pkg/db/postgres"
	dbgen "github.com/lgc202/ingate/internal/pkg/db/postgres/gen"
	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
	gatewayclient "github.com/lgc202/ingate/pkg/generated/clientset/versioned/typed/gateway/v1alpha1"
)

// MCPBackend 负责 MCPBackend 资源的读写、权威状态观察与实时探测读取。
type MCPBackend struct {
	client  gatewayclient.MCPBackendsGetter
	pool    postgres.Pool
	queries *dbgen.Queries
}

// NewMCPBackend 创建 MCPBackend 存储门面。
func NewMCPBackend(client gatewayclient.MCPBackendsGetter, pool postgres.Pool) *MCPBackend {
	return &MCPBackend{client: client, pool: pool, queries: newQueries(pool)}
}

// Create 在 API Server 创建 MCPBackend 并返回服务端保存后的状态。
func (b *MCPBackend) Create(ctx context.Context, namespace, name string, spec gatewayv1alpha1.MCPBackendSpec) (types.Resource[gatewayv1alpha1.MCPBackendSpec], error) {
	item := &gatewayv1alpha1.MCPBackend{
		ObjectMeta: metav1.ObjectMeta{Namespace: namespace, Name: name},
		Spec:       *spec.DeepCopy(),
	}

	return createResource(ctx, b.client.MCPBackends(namespace), item, mcpBackendSpec)
}

// Get 从 PostgreSQL 查询模型读取单个 MCPBackend。
func (b *MCPBackend) Get(ctx context.Context, namespace, name string) (types.Resource[gatewayv1alpha1.MCPBackendSpec], error) {
	row, err := b.queries.GetMCPBackend(ctx, dbgen.GetMCPBackendParams{Namespace: namespace, Name: name})
	if err != nil {
		return types.Resource[gatewayv1alpha1.MCPBackendSpec]{}, translateDBError(err)
	}

	return mcpBackendFromDB(row), nil
}

// List 从 PostgreSQL 查询模型分页列出 MCPBackend。
func (b *MCPBackend) List(ctx context.Context, params types.ListParams) (types.Page[types.Resource[gatewayv1alpha1.MCPBackendSpec]], error) {
	return listPage(
		ctx,
		b.pool,
		params,
		func(ctx context.Context, q *dbgen.Queries, p pageQuery) (int64, error) {
			return q.CountMCPBackends(ctx, dbgen.CountMCPBackendsParams{
				Namespace:   p.Namespace,
				DisplayName: p.DisplayName,
			})
		},
		func(ctx context.Context, q *dbgen.Queries, p pageQuery) ([]dbgen.MCPBackend, error) {
			return q.ListMCPBackends(ctx, dbgen.ListMCPBackendsParams{
				Namespace:   p.Namespace,
				DisplayName: p.DisplayName,
				PageLimit:   p.Limit,
				PageOffset:  p.Offset,
			})
		},
		mcpBackendFromDB,
	)
}

// Update 核对当前版本并在 API Server 完整替换 MCPBackend Spec。
func (b *MCPBackend) Update(ctx context.Context, namespace, name, version string, spec gatewayv1alpha1.MCPBackendSpec) (types.Resource[gatewayv1alpha1.MCPBackendSpec], error) {
	return updateResource(
		ctx,
		b.client.MCPBackends(namespace),
		name,
		version,
		func(obj *gatewayv1alpha1.MCPBackend) { obj.Spec = *spec.DeepCopy() },
		mcpBackendSpec,
	)
}

// Delete 从 API Server 删除指定 MCPBackend。
func (b *MCPBackend) Delete(ctx context.Context, namespace, name string) error {
	return deleteResource(ctx, b.client.MCPBackends(namespace), name)
}

// GetFromAPI 读取 API Server 当前配置和上游引用解析状态。
func (b *MCPBackend) GetFromAPI(ctx context.Context, namespace, name string) (*gatewayv1alpha1.MCPBackend, error) {
	return getFromAPI(ctx, b.client.MCPBackends(namespace), name)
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

func mcpBackendSpec(obj *gatewayv1alpha1.MCPBackend) gatewayv1alpha1.MCPBackendSpec {
	return *obj.Spec.DeepCopy()
}
