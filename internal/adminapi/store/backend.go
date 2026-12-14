package store

import (
	"context"
	"slices"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/lgc202/ingate/internal/adminapi/errno"
	"github.com/lgc202/ingate/internal/adminapi/types"
	"github.com/lgc202/ingate/internal/pkg/db/postgres"
	dbgen "github.com/lgc202/ingate/internal/pkg/db/postgres/gen"
	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
	gatewayclient "github.com/lgc202/ingate/pkg/generated/clientset/versioned/typed/gateway/v1alpha1"
)

// Backend 负责 Backend 资源的读写、实时探测读取与批量名称查询。
type Backend struct {
	client  gatewayclient.BackendsGetter
	pool    postgres.Pool
	queries *dbgen.Queries
}

// NewBackends 创建 Backend 存储门面。
func NewBackends(client gatewayclient.BackendsGetter, pool postgres.Pool) *Backend {
	var queries *dbgen.Queries
	if pool != nil {
		queries = dbgen.New(pool)
	}

	return &Backend{client: client, pool: pool, queries: queries}
}

// Create 在 API Server 创建 Backend 并返回服务端保存后的状态。
func (b *Backend) Create(ctx context.Context, namespace, name string, spec gatewayv1alpha1.BackendSpec) (types.Resource[gatewayv1alpha1.BackendSpec], error) {
	item := &gatewayv1alpha1.Backend{
		ObjectMeta: metav1.ObjectMeta{Namespace: namespace, Name: name},
		Spec:       *spec.DeepCopy(),
	}

	created, err := b.client.Backends(namespace).Create(ctx, item, metav1.CreateOptions{})
	if err != nil {
		return types.Resource[gatewayv1alpha1.BackendSpec]{}, translateK8sError(err)
	}

	return resourceFromObject(created, *created.Spec.DeepCopy()), nil
}

// Get 从 PostgreSQL 查询模型读取单个 Backend。
func (b *Backend) Get(ctx context.Context, namespace, name string) (types.Resource[gatewayv1alpha1.BackendSpec], error) {
	row, err := b.queries.GetBackend(ctx, dbgen.GetBackendParams{Namespace: namespace, Name: name})
	if err != nil {
		return types.Resource[gatewayv1alpha1.BackendSpec]{}, translateDBError(err)
	}

	return backendFromDB(row), nil
}

// List 从 PostgreSQL 查询模型分页列出 Backend。
func (b *Backend) List(ctx context.Context, params types.ListParams) (types.Page[types.Resource[gatewayv1alpha1.BackendSpec]], error) {
	displayName := postgres.LikePattern(params.DisplayName)
	limit, offset := postgres.PageBounds(params.PageSize, params.PageNum)

	var total int64
	var rows []dbgen.Backend
	err := postgres.ReadOnlyTx(ctx, b.pool, func(q *dbgen.Queries) error {
		var err error
		total, err = q.CountBackends(ctx, dbgen.CountBackendsParams{
			Namespace:   params.Namespace,
			DisplayName: displayName,
		})
		if err != nil {
			return err
		}

		rows, err = q.ListBackends(ctx, dbgen.ListBackendsParams{
			Namespace:   params.Namespace,
			DisplayName: displayName,
			PageLimit:   limit,
			PageOffset:  offset,
		})

		return err
	})
	if err != nil {
		return types.Page[types.Resource[gatewayv1alpha1.BackendSpec]]{}, err
	}

	items := make([]types.Resource[gatewayv1alpha1.BackendSpec], len(rows))
	for i, row := range rows {
		items[i] = backendFromDB(row)
	}

	return types.Page[types.Resource[gatewayv1alpha1.BackendSpec]]{Items: items, TotalCount: total}, nil
}

// Update 核对当前版本并在 API Server 完整替换 Backend Spec。
func (b *Backend) Update(ctx context.Context, namespace, name, version string, spec gatewayv1alpha1.BackendSpec) (types.Resource[gatewayv1alpha1.BackendSpec], error) {
	current, err := b.client.Backends(namespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return types.Resource[gatewayv1alpha1.BackendSpec]{}, translateK8sError(err)
	}

	if current.ResourceVersion != version {
		return types.Resource[gatewayv1alpha1.BackendSpec]{}, errno.ErrConflict
	}

	next := current.DeepCopy()
	next.Spec = *spec.DeepCopy()

	updated, err := b.client.Backends(namespace).Update(ctx, next, metav1.UpdateOptions{})
	if err != nil {
		return types.Resource[gatewayv1alpha1.BackendSpec]{}, translateK8sError(err)
	}

	return resourceFromObject(updated, *updated.Spec.DeepCopy()), nil
}

// Delete 从 API Server 删除指定 Backend。
func (b *Backend) Delete(ctx context.Context, namespace, name string) error {
	return translateK8sError(b.client.Backends(namespace).Delete(ctx, name, metav1.DeleteOptions{}))
}

// GetFromAPI 读取 API Server 当前保存的网络后端，用于实时探测。
func (b *Backend) GetFromAPI(ctx context.Context, namespace, name string) (*gatewayv1alpha1.Backend, error) {
	backend, err := b.client.Backends(namespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return nil, translateK8sError(err)
	}

	return backend, nil
}

// GetByNames 从 PostgreSQL 查询模型按名称批量读取指定命名空间的 Backend。
func (b *Backend) GetByNames(
	ctx context.Context,
	namespace string,
	names []string,
) (map[string]types.Resource[gatewayv1alpha1.BackendSpec], error) {
	unique := make([]string, 0, len(names))
	for _, name := range names {
		if name != "" {
			unique = append(unique, name)
		}
	}

	if len(unique) == 0 {
		return map[string]types.Resource[gatewayv1alpha1.BackendSpec]{}, nil
	}

	slices.Sort(unique)
	unique = slices.Compact(unique)

	rows, err := b.queries.GetBackendsByNames(ctx, dbgen.GetBackendsByNamesParams{
		Namespace: namespace,
		Names:     unique,
	})
	if err != nil {
		return nil, err
	}

	result := make(map[string]types.Resource[gatewayv1alpha1.BackendSpec], len(rows))
	for _, row := range rows {
		result[row.Name] = backendFromDB(row)
	}

	return result, nil
}

func backendFromDB(backend dbgen.Backend) types.Resource[gatewayv1alpha1.BackendSpec] {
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

	return types.Resource[gatewayv1alpha1.BackendSpec]{
		Namespace:  backend.Namespace,
		Name:       backend.Name,
		Version:    backend.Version,
		CreateTime: backend.CreatedAt,
		Spec:       gatewayv1alpha1.BackendSpec{DisplayName: backend.DisplayName, Endpoints: endpoints, TLS: tls},
	}
}
