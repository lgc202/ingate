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

// AIBackend 负责 AIBackend 资源的读写、权威状态观察与实时探测读取。
type AIBackend struct {
	client  gatewayclient.AIBackendsGetter
	pool    postgres.Pool
	queries *dbgen.Queries
}

// NewAIBackend 创建 AIBackend 存储门面。
func NewAIBackend(client gatewayclient.AIBackendsGetter, pool postgres.Pool) *AIBackend {
	return &AIBackend{client: client, pool: pool, queries: newQueries(pool)}
}

// Create 在 API Server 创建 AIBackend 并返回服务端保存后的状态。
func (b *AIBackend) Create(ctx context.Context, namespace, name string, spec gatewayv1alpha1.AIBackendSpec) (types.Resource[gatewayv1alpha1.AIBackendSpec], error) {
	item := &gatewayv1alpha1.AIBackend{
		ObjectMeta: metav1.ObjectMeta{Namespace: namespace, Name: name},
		Spec:       *spec.DeepCopy(),
	}

	return createResource(ctx, b.client.AIBackends(namespace), item, aiBackendSpec)
}

// Get 从 PostgreSQL 查询模型读取单个 AIBackend。
func (b *AIBackend) Get(ctx context.Context, namespace, name string) (types.Resource[gatewayv1alpha1.AIBackendSpec], error) {
	row, err := b.queries.GetAIBackend(ctx, dbgen.GetAIBackendParams{Namespace: namespace, Name: name})
	if err != nil {
		return types.Resource[gatewayv1alpha1.AIBackendSpec]{}, translateDBError(err)
	}

	return aiBackendFromDB(row), nil
}

// List 从 PostgreSQL 查询模型分页列出 AIBackend。
func (b *AIBackend) List(ctx context.Context, params types.ListParams) (types.Page[types.Resource[gatewayv1alpha1.AIBackendSpec]], error) {
	return listPage(
		ctx,
		b.pool,
		params,
		func(ctx context.Context, q *dbgen.Queries, p pageQuery) (int64, error) {
			return q.CountAIBackends(ctx, dbgen.CountAIBackendsParams{
				Namespace:   p.Namespace,
				DisplayName: p.DisplayName,
			})
		},
		func(ctx context.Context, q *dbgen.Queries, p pageQuery) ([]dbgen.AIBackend, error) {
			return q.ListAIBackends(ctx, dbgen.ListAIBackendsParams{
				Namespace:   p.Namespace,
				DisplayName: p.DisplayName,
				PageLimit:   p.Limit,
				PageOffset:  p.Offset,
			})
		},
		aiBackendFromDB,
	)
}

// Update 核对当前版本并在 API Server 完整替换 AIBackend Spec。
func (b *AIBackend) Update(ctx context.Context, namespace, name, version string, spec gatewayv1alpha1.AIBackendSpec) (types.Resource[gatewayv1alpha1.AIBackendSpec], error) {
	return updateResource(
		ctx,
		b.client.AIBackends(namespace),
		name,
		version,
		func(obj *gatewayv1alpha1.AIBackend) { obj.Spec = *spec.DeepCopy() },
		aiBackendSpec,
	)
}

// Delete 从 API Server 删除指定 AIBackend。
func (b *AIBackend) Delete(ctx context.Context, namespace, name string) error {
	return deleteResource(ctx, b.client.AIBackends(namespace), name)
}

// GetFromAPI 读取 API Server 当前配置和上游引用解析状态。
func (b *AIBackend) GetFromAPI(ctx context.Context, namespace, name string) (*gatewayv1alpha1.AIBackend, error) {
	return getFromAPI(ctx, b.client.AIBackends(namespace), name)
}

// GetObservation 读取单个模型服务的权威凭据解析状态。
func (b *AIBackend) GetObservation(ctx context.Context, namespace, name string) (UpstreamObservation, error) {
	item, err := b.GetFromAPI(ctx, namespace, name)
	if err != nil {
		return UpstreamObservation{}, err
	}

	return UpstreamObservation{Policy: item.Spec.SecurityPolicy, Generation: item.Generation, Conditions: item.Status.Conditions}, nil
}

// ListObservations 批量读取同一空间内模型服务的权威凭据解析状态。
func (b *AIBackend) ListObservations(ctx context.Context, namespace string) (map[string]UpstreamObservation, error) {
	list, err := b.client.AIBackends(namespace).List(ctx, metav1.ListOptions{})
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

func aiBackendSpec(obj *gatewayv1alpha1.AIBackend) gatewayv1alpha1.AIBackendSpec {
	return *obj.Spec.DeepCopy()
}
