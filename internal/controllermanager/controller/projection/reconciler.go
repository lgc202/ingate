// Package projection 将声明式资源同步到面向产品查询的 MySQL 模型。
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
)

const initialSyncName = "_initial-sync"

// ProjectionReconciler 同步单个声明式资源，并在启动时清理过期查询记录。
type ProjectionReconciler[T client.Object, L client.ObjectList, M any] struct {
	client   client.Client
	name     string
	object   T
	list     L
	project  func(T) M
	upsert   func(context.Context, M) error
	remove   func(context.Context, string, string) error
	listKeys func(context.Context) ([]client.ObjectKey, error)
}

func newProjectionReconciler[T client.Object, L client.ObjectList, M any](
	apiClient client.Client,
	name string,
	object T,
	list L,
	project func(T) M,
	upsert func(context.Context, M) error,
	remove func(context.Context, string, string) error,
	listKeys func(context.Context) ([]client.ObjectKey, error),
) *ProjectionReconciler[T, L, M] {
	return &ProjectionReconciler[T, L, M]{
		client: apiClient, name: name, object: object, list: list,
		project: project, upsert: upsert, remove: remove, listKeys: listKeys,
	}
}

// SetupWithManager 注册资源监听和启动全量对账。
func (r *ProjectionReconciler[T, L, M]) SetupWithManager(manager ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(manager).
		Named(r.name).
		For(r.object).
		WatchesRawSource(source.Func(enqueueInitialSync)).
		WithOptions(controller.Options{MaxConcurrentReconciles: 1}).
		Complete(r)
}

// Reconcile 更新指定记录，或执行启动全量对账。
func (r *ProjectionReconciler[T, L, M]) Reconcile(ctx context.Context, request ctrl.Request) (ctrl.Result, error) {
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

func (r *ProjectionReconciler[T, L, M]) syncAll(ctx context.Context) error {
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

func (r *ProjectionReconciler[T, L, M]) sync(ctx context.Context, object T) error {
	if err := r.upsert(ctx, r.project(object)); err != nil {
		return fmt.Errorf("upsert %s record %q: %w", r.name, client.ObjectKeyFromObject(object), err)
	}

	return nil
}

func (r *ProjectionReconciler[T, L, M]) delete(ctx context.Context, key client.ObjectKey) error {
	if err := r.remove(ctx, key.Namespace, key.Name); err != nil {
		return fmt.Errorf("delete %s record %q: %w", r.name, key, err)
	}

	return nil
}

func enqueueInitialSync(_ context.Context, queue workqueue.TypedRateLimitingInterface[reconcile.Request]) error {
	queue.Add(reconcile.Request{NamespacedName: client.ObjectKey{Name: initialSyncName}})

	return nil
}
