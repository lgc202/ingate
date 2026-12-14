package store

import (
	"context"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/lgc202/ingate/internal/adminapi/errno"
	"github.com/lgc202/ingate/internal/adminapi/types"
	"github.com/lgc202/ingate/internal/pkg/db/postgres"
	dbgen "github.com/lgc202/ingate/internal/pkg/db/postgres/gen"
	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
	gatewayclient "github.com/lgc202/ingate/pkg/generated/clientset/versioned/typed/gateway/v1alpha1"
)

// UpstreamObservation 保存 API Server 中上游服务的权威配置与引用解析状态。
type UpstreamObservation struct {
	Policy     *gatewayv1alpha1.UpstreamSecurityPolicy
	Generation int64
	Conditions []metav1.Condition
}

// AIBackend 负责 AIBackend 资源的读写、权威状态观察与实时探测读取。
type AIBackend struct {
	client  gatewayclient.AIBackendsGetter
	pool    postgres.Pool
	queries *dbgen.Queries
}

// NewAIBackends 创建 AIBackend 存储门面。
func NewAIBackends(client gatewayclient.AIBackendsGetter, pool postgres.Pool) *AIBackend {
	var queries *dbgen.Queries
	if pool != nil {
		queries = dbgen.New(pool)
	}

	return &AIBackend{client: client, pool: pool, queries: queries}
}

// Create 在 API Server 创建 AIBackend 并返回服务端保存后的状态。
func (b *AIBackend) Create(ctx context.Context, namespace, name string, spec gatewayv1alpha1.AIBackendSpec) (types.Resource[gatewayv1alpha1.AIBackendSpec], error) {
	item := &gatewayv1alpha1.AIBackend{
		ObjectMeta: metav1.ObjectMeta{Namespace: namespace, Name: name},
		Spec:       *spec.DeepCopy(),
	}

	created, err := b.client.AIBackends(namespace).Create(ctx, item, metav1.CreateOptions{})
	if err != nil {
		return types.Resource[gatewayv1alpha1.AIBackendSpec]{}, translateK8sError(err)
	}

	return resourceFromObject(created, *created.Spec.DeepCopy()), nil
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
	displayName := postgres.LikePattern(params.DisplayName)
	limit, offset := postgres.PageBounds(params.PageSize, params.PageNum)

	var total int64
	var rows []dbgen.AIBackend
	err := postgres.ReadOnlyTx(ctx, b.pool, func(q *dbgen.Queries) error {
		var err error
		total, err = q.CountAIBackends(ctx, dbgen.CountAIBackendsParams{
			Namespace:   params.Namespace,
			DisplayName: displayName,
		})
		if err != nil {
			return err
		}

		rows, err = q.ListAIBackends(ctx, dbgen.ListAIBackendsParams{
			Namespace:   params.Namespace,
			DisplayName: displayName,
			PageLimit:   limit,
			PageOffset:  offset,
		})

		return err
	})
	if err != nil {
		return types.Page[types.Resource[gatewayv1alpha1.AIBackendSpec]]{}, err
	}

	items := make([]types.Resource[gatewayv1alpha1.AIBackendSpec], len(rows))
	for i, row := range rows {
		items[i] = aiBackendFromDB(row)
	}

	return types.Page[types.Resource[gatewayv1alpha1.AIBackendSpec]]{Items: items, TotalCount: total}, nil
}

// Update 核对当前版本并在 API Server 完整替换 AIBackend Spec。
func (b *AIBackend) Update(ctx context.Context, namespace, name, version string, spec gatewayv1alpha1.AIBackendSpec) (types.Resource[gatewayv1alpha1.AIBackendSpec], error) {
	current, err := b.client.AIBackends(namespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return types.Resource[gatewayv1alpha1.AIBackendSpec]{}, translateK8sError(err)
	}

	if current.ResourceVersion != version {
		return types.Resource[gatewayv1alpha1.AIBackendSpec]{}, errno.ErrConflict
	}

	next := current.DeepCopy()
	next.Spec = *spec.DeepCopy()

	updated, err := b.client.AIBackends(namespace).Update(ctx, next, metav1.UpdateOptions{})
	if err != nil {
		return types.Resource[gatewayv1alpha1.AIBackendSpec]{}, translateK8sError(err)
	}

	return resourceFromObject(updated, *updated.Spec.DeepCopy()), nil
}

// Delete 从 API Server 删除指定 AIBackend。
func (b *AIBackend) Delete(ctx context.Context, namespace, name string) error {
	return translateK8sError(b.client.AIBackends(namespace).Delete(ctx, name, metav1.DeleteOptions{}))
}

// GetFromAPI 读取 API Server 当前配置和上游引用解析状态。
func (b *AIBackend) GetFromAPI(ctx context.Context, namespace, name string) (*gatewayv1alpha1.AIBackend, error) {
	item, err := b.client.AIBackends(namespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return nil, translateK8sError(err)
	}

	return item, nil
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

func aiBackendFromDB(backend dbgen.AIBackend) types.Resource[gatewayv1alpha1.AIBackendSpec] {
	return types.Resource[gatewayv1alpha1.AIBackendSpec]{
		Namespace:  backend.Namespace,
		Name:       backend.Name,
		Version:    backend.Version,
		CreateTime: backend.CreatedAt,
		Spec: gatewayv1alpha1.AIBackendSpec{
			DisplayName: backend.DisplayName,
			BackendRef:  gatewayv1alpha1.BackendReference{Name: backend.BackendName},
			Schema: gatewayv1alpha1.APISchema{
				Name:   gatewayv1alpha1.APISchemaName(backend.SchemaName),
				Prefix: backend.SchemaPrefix,
			},
			SecurityPolicy: upstreamSecurityPolicyFromDB(backend.SecurityPolicy),
		},
	}
}
