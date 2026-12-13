// Package projection 将 7 类网关声明式资源同步到面向产品查询的 PostgreSQL 投影表。
// 启动时执行一次全量对账并清理过期记录，随后按 controller-runtime 事件增量同步。
package projection

import (
	"context"
	"fmt"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/util/workqueue"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
	"sigs.k8s.io/controller-runtime/pkg/source"

	"github.com/lgc202/ingate/internal/pkg/db"
	dbgen "github.com/lgc202/ingate/internal/pkg/db/gen"
	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
)

const initialSyncName = "_initial-sync"

// Reconciler 同步单个声明式资源到 PostgreSQL 查询表，并在启动时清理过期记录。
type Reconciler[T client.Object, L client.ObjectList, M any] struct {
	client   client.Client
	name     string
	object   T
	list     L
	project  func(T) M
	upsert   func(context.Context, M) error
	remove   func(context.Context, string, string) error
	listKeys func(context.Context) ([]client.ObjectKey, error)
}

// SetupAll 向 Manager 注册全部 7 类网关资源的 PostgreSQL 查询投影控制器。
func SetupAll(manager ctrl.Manager, pool db.Pool) error {
	c := manager.GetClient()
	q := dbgen.New(pool)
	setups := []struct {
		name  string
		setup func(ctrl.Manager) error
	}{
		{name: "Gateway", setup: newGateway(c, q).setupWithManager},
		{name: "HTTPRoute", setup: newHTTPRoute(c, q).setupWithManager},
		{name: "Backend", setup: newBackend(c, q).setupWithManager},
		{name: "AIBackend", setup: newAIBackend(c, q).setupWithManager},
		{name: "ModelRoute", setup: newModelRoute(c, q).setupWithManager},
		{name: "MCPBackend", setup: newMCPBackend(c, q).setupWithManager},
		{name: "MCPRoute", setup: newMCPRoute(c, q).setupWithManager},
	}
	for _, item := range setups {
		if err := item.setup(manager); err != nil {
			return fmt.Errorf("setup %s projection controller: %w", item.name, err)
		}
	}

	return nil
}

// Reconcile 更新指定资源的查询投影，或在收到初始同步事件时执行全量对账。
func (r *Reconciler[T, L, M]) Reconcile(ctx context.Context, request ctrl.Request) (ctrl.Result, error) {
	if request.Namespace == "" && request.Name == initialSyncName {
		return ctrl.Result{}, r.syncAll(ctx)
	}

	key := request.NamespacedName
	object := r.object.DeepCopyObject().(T)
	if err := r.client.Get(ctx, key, object); err != nil {
		if apierrors.IsNotFound(err) {
			return ctrl.Result{}, r.delete(ctx, key)
		}

		return ctrl.Result{}, fmt.Errorf("get %s object %q: %w", r.name, key, err)
	}

	return ctrl.Result{}, r.sync(ctx, object)
}

func (r *Reconciler[T, L, M]) setupWithManager(manager ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(manager).
		Named(r.name).
		For(r.object).
		WatchesRawSource(source.Func(enqueueInitialSync)).
		WithOptions(controller.Options{MaxConcurrentReconciles: 1}).
		Complete(r)
}

func (r *Reconciler[T, L, M]) syncAll(ctx context.Context) error {
	list := r.list.DeepCopyObject().(L)
	if err := r.client.List(ctx, list); err != nil {
		return fmt.Errorf("list %s objects: %w", r.name, err)
	}

	current := make(map[client.ObjectKey]struct{})
	if err := meta.EachListItem(list, func(item runtime.Object) error {
		object, ok := item.(T)
		if !ok {
			return fmt.Errorf("%s list contains unexpected object type %T", r.name, item)
		}

		current[client.ObjectKeyFromObject(object)] = struct{}{}

		return r.sync(ctx, object)
	}); err != nil {
		return err
	}

	stored, err := r.listKeys(ctx)
	if err != nil {
		return fmt.Errorf("list %s records: %w", r.name, err)
	}

	for _, key := range stored {
		if _, exists := current[key]; exists {
			continue
		}

		if err := r.delete(ctx, key); err != nil {
			return err
		}
	}

	return nil
}

func (r *Reconciler[T, L, M]) sync(ctx context.Context, object T) error {
	if err := r.upsert(ctx, r.project(object)); err != nil {
		return fmt.Errorf("upsert %s record %q: %w", r.name, client.ObjectKeyFromObject(object), err)
	}

	return nil
}

func (r *Reconciler[T, L, M]) delete(ctx context.Context, key client.ObjectKey) error {
	if err := r.remove(ctx, key.Namespace, key.Name); err != nil {
		return fmt.Errorf("delete %s record %q: %w", r.name, key, err)
	}

	return nil
}

func newReconciler[T client.Object, L client.ObjectList, M any](
	apiClient client.Client,
	name string,
	object T,
	list L,
	project func(T) M,
	upsert func(context.Context, M) error,
	remove func(context.Context, string, string) error,
	listKeys func(context.Context) ([]client.ObjectKey, error),
) *Reconciler[T, L, M] {
	return &Reconciler[T, L, M]{
		client: apiClient, name: name, object: object, list: list,
		project: project, upsert: upsert, remove: remove, listKeys: listKeys,
	}
}

func newGateway(apiClient client.Client, q *dbgen.Queries) *Reconciler[*gatewayv1alpha1.Gateway, *gatewayv1alpha1.GatewayList, dbgen.UpsertGatewayParams] {
	return newReconciler(
		apiClient, "gateway-projection", &gatewayv1alpha1.Gateway{}, &gatewayv1alpha1.GatewayList{},
		gatewayToProjection,
		q.UpsertGateway,
		func(ctx context.Context, namespace, name string) error {
			return q.DeleteGateway(ctx, dbgen.DeleteGatewayParams{Namespace: namespace, Name: name})
		},
		func(ctx context.Context) ([]client.ObjectKey, error) {
			rows, err := q.ListGatewayKeys(ctx)
			if err != nil {
				return nil, err
			}

			keys := make([]client.ObjectKey, len(rows))
			for i, row := range rows {
				keys[i] = client.ObjectKey{Namespace: row.Namespace, Name: row.Name}
			}

			return keys, nil
		},
	)
}

func newHTTPRoute(apiClient client.Client, q *dbgen.Queries) *Reconciler[*gatewayv1alpha1.HTTPRoute, *gatewayv1alpha1.HTTPRouteList, dbgen.UpsertHTTPRouteParams] {
	return newReconciler(
		apiClient, "httproute-projection", &gatewayv1alpha1.HTTPRoute{}, &gatewayv1alpha1.HTTPRouteList{},
		routeToProjection,
		q.UpsertHTTPRoute,
		func(ctx context.Context, namespace, name string) error {
			return q.DeleteHTTPRoute(ctx, dbgen.DeleteHTTPRouteParams{Namespace: namespace, Name: name})
		},
		func(ctx context.Context) ([]client.ObjectKey, error) {
			rows, err := q.ListHTTPRouteKeys(ctx)
			if err != nil {
				return nil, err
			}

			keys := make([]client.ObjectKey, len(rows))
			for i, row := range rows {
				keys[i] = client.ObjectKey{Namespace: row.Namespace, Name: row.Name}
			}

			return keys, nil
		},
	)
}

func newBackend(apiClient client.Client, q *dbgen.Queries) *Reconciler[*gatewayv1alpha1.Backend, *gatewayv1alpha1.BackendList, dbgen.UpsertBackendParams] {
	return newReconciler(
		apiClient, "backend-projection", &gatewayv1alpha1.Backend{}, &gatewayv1alpha1.BackendList{},
		backendToProjection,
		q.UpsertBackend,
		func(ctx context.Context, namespace, name string) error {
			return q.DeleteBackend(ctx, dbgen.DeleteBackendParams{Namespace: namespace, Name: name})
		},
		func(ctx context.Context) ([]client.ObjectKey, error) {
			rows, err := q.ListBackendKeys(ctx)
			if err != nil {
				return nil, err
			}

			keys := make([]client.ObjectKey, len(rows))
			for i, row := range rows {
				keys[i] = client.ObjectKey{Namespace: row.Namespace, Name: row.Name}
			}

			return keys, nil
		},
	)
}

func newAIBackend(apiClient client.Client, q *dbgen.Queries) *Reconciler[*gatewayv1alpha1.AIBackend, *gatewayv1alpha1.AIBackendList, dbgen.UpsertAIBackendParams] {
	return newReconciler(
		apiClient, "aibackend-projection", &gatewayv1alpha1.AIBackend{}, &gatewayv1alpha1.AIBackendList{},
		aiBackendToProjection,
		q.UpsertAIBackend,
		func(ctx context.Context, namespace, name string) error {
			return q.DeleteAIBackend(ctx, dbgen.DeleteAIBackendParams{Namespace: namespace, Name: name})
		},
		func(ctx context.Context) ([]client.ObjectKey, error) {
			rows, err := q.ListAIBackendKeys(ctx)
			if err != nil {
				return nil, err
			}

			keys := make([]client.ObjectKey, len(rows))
			for i, row := range rows {
				keys[i] = client.ObjectKey{Namespace: row.Namespace, Name: row.Name}
			}

			return keys, nil
		},
	)
}

func newModelRoute(apiClient client.Client, q *dbgen.Queries) *Reconciler[*gatewayv1alpha1.ModelRoute, *gatewayv1alpha1.ModelRouteList, dbgen.UpsertModelRouteParams] {
	return newReconciler(
		apiClient, "modelroute-projection", &gatewayv1alpha1.ModelRoute{}, &gatewayv1alpha1.ModelRouteList{},
		modelRouteToProjection,
		q.UpsertModelRoute,
		func(ctx context.Context, namespace, name string) error {
			return q.DeleteModelRoute(ctx, dbgen.DeleteModelRouteParams{Namespace: namespace, Name: name})
		},
		func(ctx context.Context) ([]client.ObjectKey, error) {
			rows, err := q.ListModelRouteKeys(ctx)
			if err != nil {
				return nil, err
			}

			keys := make([]client.ObjectKey, len(rows))
			for i, row := range rows {
				keys[i] = client.ObjectKey{Namespace: row.Namespace, Name: row.Name}
			}

			return keys, nil
		},
	)
}

func newMCPBackend(apiClient client.Client, q *dbgen.Queries) *Reconciler[*gatewayv1alpha1.MCPBackend, *gatewayv1alpha1.MCPBackendList, dbgen.UpsertMCPBackendParams] {
	return newReconciler(
		apiClient, "mcpbackend-projection", &gatewayv1alpha1.MCPBackend{}, &gatewayv1alpha1.MCPBackendList{},
		mcpBackendToProjection,
		q.UpsertMCPBackend,
		func(ctx context.Context, namespace, name string) error {
			return q.DeleteMCPBackend(ctx, dbgen.DeleteMCPBackendParams{Namespace: namespace, Name: name})
		},
		func(ctx context.Context) ([]client.ObjectKey, error) {
			rows, err := q.ListMCPBackendKeys(ctx)
			if err != nil {
				return nil, err
			}

			keys := make([]client.ObjectKey, len(rows))
			for i, row := range rows {
				keys[i] = client.ObjectKey{Namespace: row.Namespace, Name: row.Name}
			}

			return keys, nil
		},
	)
}

func newMCPRoute(apiClient client.Client, q *dbgen.Queries) *Reconciler[*gatewayv1alpha1.MCPRoute, *gatewayv1alpha1.MCPRouteList, dbgen.UpsertMCPRouteParams] {
	return newReconciler(
		apiClient, "mcproute-projection", &gatewayv1alpha1.MCPRoute{}, &gatewayv1alpha1.MCPRouteList{},
		mcpRouteToProjection,
		q.UpsertMCPRoute,
		func(ctx context.Context, namespace, name string) error {
			return q.DeleteMCPRoute(ctx, dbgen.DeleteMCPRouteParams{Namespace: namespace, Name: name})
		},
		func(ctx context.Context) ([]client.ObjectKey, error) {
			rows, err := q.ListMCPRouteKeys(ctx)
			if err != nil {
				return nil, err
			}

			keys := make([]client.ObjectKey, len(rows))
			for i, row := range rows {
				keys[i] = client.ObjectKey{Namespace: row.Namespace, Name: row.Name}
			}

			return keys, nil
		},
	)
}

func enqueueInitialSync(_ context.Context, queue workqueue.TypedRateLimitingInterface[reconcile.Request]) error {
	queue.Add(reconcile.Request{NamespacedName: client.ObjectKey{Name: initialSyncName}})

	return nil
}
