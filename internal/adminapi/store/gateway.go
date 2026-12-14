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

// Gateway 负责 Gateway 资源的写入（API Server）与投影读取（PostgreSQL）。
type Gateway struct {
	client  gatewayclient.GatewaysGetter
	pool    postgres.Pool
	queries *dbgen.Queries
}

// NewGateways 创建 Gateway 存储门面。
func NewGateways(client gatewayclient.GatewaysGetter, pool postgres.Pool) *Gateway {
	var queries *dbgen.Queries
	if pool != nil {
		queries = dbgen.New(pool)
	}

	return &Gateway{client: client, pool: pool, queries: queries}
}

// Create 在 API Server 创建 Gateway 并返回服务端保存后的状态。
func (g *Gateway) Create(ctx context.Context, namespace, name string, spec gatewayv1alpha1.GatewaySpec) (types.Resource[gatewayv1alpha1.GatewaySpec], error) {
	item := &gatewayv1alpha1.Gateway{
		ObjectMeta: metav1.ObjectMeta{Namespace: namespace, Name: name},
		Spec:       *spec.DeepCopy(),
	}

	created, err := g.client.Gateways(namespace).Create(ctx, item, metav1.CreateOptions{})
	if err != nil {
		return types.Resource[gatewayv1alpha1.GatewaySpec]{}, translateK8sError(err)
	}

	return resourceFromObject(created, *created.Spec.DeepCopy()), nil
}

// Get 从 PostgreSQL 查询模型读取单个 Gateway。
func (g *Gateway) Get(ctx context.Context, namespace, name string) (types.Resource[gatewayv1alpha1.GatewaySpec], error) {
	row, err := g.queries.GetGateway(ctx, dbgen.GetGatewayParams{Namespace: namespace, Name: name})
	if err != nil {
		return types.Resource[gatewayv1alpha1.GatewaySpec]{}, translateDBError(err)
	}

	return gatewayFromDB(row), nil
}

// List 从 PostgreSQL 查询模型分页列出 Gateway。
func (g *Gateway) List(ctx context.Context, params types.ListParams) (types.Page[types.Resource[gatewayv1alpha1.GatewaySpec]], error) {
	displayName := postgres.LikePattern(params.DisplayName)
	limit, offset := postgres.PageBounds(params.PageSize, params.PageNum)

	var total int64
	var rows []dbgen.Gateway
	err := postgres.ReadOnlyTx(ctx, g.pool, func(q *dbgen.Queries) error {
		var err error
		total, err = q.CountGateways(ctx, dbgen.CountGatewaysParams{
			Namespace:   params.Namespace,
			DisplayName: displayName,
		})
		if err != nil {
			return err
		}

		rows, err = q.ListGateways(ctx, dbgen.ListGatewaysParams{
			Namespace:   params.Namespace,
			DisplayName: displayName,
			PageLimit:   limit,
			PageOffset:  offset,
		})

		return err
	})
	if err != nil {
		return types.Page[types.Resource[gatewayv1alpha1.GatewaySpec]]{}, err
	}

	items := make([]types.Resource[gatewayv1alpha1.GatewaySpec], len(rows))
	for i, row := range rows {
		items[i] = gatewayFromDB(row)
	}

	return types.Page[types.Resource[gatewayv1alpha1.GatewaySpec]]{Items: items, TotalCount: total}, nil
}

// Update 核对当前版本并在 API Server 完整替换 Gateway Spec。
func (g *Gateway) Update(ctx context.Context, namespace, name, version string, spec gatewayv1alpha1.GatewaySpec) (types.Resource[gatewayv1alpha1.GatewaySpec], error) {
	current, err := g.client.Gateways(namespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return types.Resource[gatewayv1alpha1.GatewaySpec]{}, translateK8sError(err)
	}

	if current.ResourceVersion != version {
		return types.Resource[gatewayv1alpha1.GatewaySpec]{}, errno.ErrConflict
	}

	next := current.DeepCopy()
	next.Spec = *spec.DeepCopy()

	updated, err := g.client.Gateways(namespace).Update(ctx, next, metav1.UpdateOptions{})
	if err != nil {
		return types.Resource[gatewayv1alpha1.GatewaySpec]{}, translateK8sError(err)
	}

	return resourceFromObject(updated, *updated.Spec.DeepCopy()), nil
}

// Delete 从 API Server 删除指定 Gateway。
func (g *Gateway) Delete(ctx context.Context, namespace, name string) error {
	return translateK8sError(g.client.Gateways(namespace).Delete(ctx, name, metav1.DeleteOptions{}))
}

func gatewayFromDB(gateway dbgen.Gateway) types.Resource[gatewayv1alpha1.GatewaySpec] {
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

	return types.Resource[gatewayv1alpha1.GatewaySpec]{
		Namespace:  gateway.Namespace,
		Name:       gateway.Name,
		Version:    gateway.Version,
		CreateTime: gateway.CreatedAt,
		Spec:       gatewayv1alpha1.GatewaySpec{DisplayName: gateway.DisplayName, Listeners: listeners},
	}
}
