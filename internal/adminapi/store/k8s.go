package store

import (
	"context"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/lgc202/ingate/internal/adminapi/types"
	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
)

// UpstreamObservation 保存 API Server 中上游服务的权威配置与引用解析状态。
type UpstreamObservation struct {
	Policy     *gatewayv1alpha1.UpstreamSecurityPolicy
	Generation int64
	Conditions []metav1.Condition
}

type k8sResourceClient[Obj metav1.Object] interface {
	Create(ctx context.Context, obj Obj, opts metav1.CreateOptions) (Obj, error)
	Get(ctx context.Context, name string, opts metav1.GetOptions) (Obj, error)
	Update(ctx context.Context, obj Obj, opts metav1.UpdateOptions) (Obj, error)
	Delete(ctx context.Context, name string, opts metav1.DeleteOptions) error
}

type copyableObject[Obj any] interface {
	metav1.Object
	DeepCopy() Obj
}

func createResource[Obj metav1.Object, S any](
	ctx context.Context,
	client k8sResourceClient[Obj],
	item Obj,
	specOf func(Obj) S,
) (types.Resource[S], error) {
	created, err := client.Create(ctx, item, metav1.CreateOptions{})
	if err != nil {
		return types.Resource[S]{}, translateK8sError(err)
	}

	return resourceFromObject(created, specOf(created)), nil
}

func getFromAPI[Obj metav1.Object](
	ctx context.Context,
	client k8sResourceClient[Obj],
	name string,
) (Obj, error) {
	item, err := client.Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		var zero Obj

		return zero, translateK8sError(err)
	}

	return item, nil
}

func updateResource[Obj copyableObject[Obj], S any](
	ctx context.Context,
	client k8sResourceClient[Obj],
	name, version string,
	setSpec func(Obj),
	specOf func(Obj) S,
) (types.Resource[S], error) {
	current, err := client.Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return types.Resource[S]{}, translateK8sError(err)
	}

	if current.GetResourceVersion() != version {
		return types.Resource[S]{}, ErrConflict
	}

	next := current.DeepCopy()
	setSpec(next)

	updated, err := client.Update(ctx, next, metav1.UpdateOptions{})
	if err != nil {
		return types.Resource[S]{}, translateK8sError(err)
	}

	return resourceFromObject(updated, specOf(updated)), nil
}

func deleteResource[Obj metav1.Object](
	ctx context.Context,
	client k8sResourceClient[Obj],
	name string,
) error {
	return translateK8sError(client.Delete(ctx, name, metav1.DeleteOptions{}))
}

func resourceFromObject[S any](obj metav1.Object, spec S) types.Resource[S] {
	return types.Resource[S]{
		Namespace:   obj.GetNamespace(),
		Name:        obj.GetName(),
		Version:     obj.GetResourceVersion(),
		CreateTime:  obj.GetCreationTimestamp().Time,
		UID:         string(obj.GetUID()),
		Terminating: !obj.GetDeletionTimestamp().IsZero(),
		Spec:        spec,
	}
}
