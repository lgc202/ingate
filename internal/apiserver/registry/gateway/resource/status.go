// Package resource provides common storage and strategies for gateway resources.
package resource

import (
	"context"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	genericregistry "k8s.io/apiserver/pkg/registry/generic/registry"
	"k8s.io/apiserver/pkg/registry/rest"
	"sigs.k8s.io/structured-merge-diff/v6/fieldpath"
)

// StatusREST exposes only the operations supported by a status subresource.
type StatusREST[T runtime.Object] struct {
	store     genericregistry.Store
	newObject func() T
}

type statusStrategy interface {
	rest.RESTUpdateStrategy
	rest.ResetFieldsStrategy
}

var (
	_ rest.Patcher             = (*StatusREST[runtime.Object])(nil)
	_ rest.ResetFieldsStrategy = (*StatusREST[runtime.Object])(nil)
	_ rest.TableConvertor      = (*StatusREST[runtime.Object])(nil)
)

// NewStatusREST shares the primary resource's storage while using a separate update strategy.
func NewStatusREST[T runtime.Object](store *genericregistry.Store, strategy statusStrategy, newObject func() T) *StatusREST[T] {
	status := &StatusREST[T]{store: *store, newObject: newObject}
	status.store.UpdateStrategy = strategy
	status.store.ResetFieldsStrategy = strategy

	return status
}

// New returns an empty resource for decoding a status request.
func (r *StatusREST[T]) New() runtime.Object {
	return r.newObject()
}

// Destroy leaves cleanup of the shared storage to the main resource.
func (*StatusREST[T]) Destroy() {}

// Get reads the resource used by a status request or patch.
func (r *StatusREST[T]) Get(ctx context.Context, name string, options *metav1.GetOptions) (runtime.Object, error) {
	return r.store.Get(ctx, name, options)
}

// Update applies a status update without allowing creation through the subresource.
func (r *StatusREST[T]) Update(
	ctx context.Context,
	name string,
	objInfo rest.UpdatedObjectInfo,
	createValidation rest.ValidateObjectFunc,
	updateValidation rest.ValidateObjectUpdateFunc,
	_ bool,
	options *metav1.UpdateOptions,
) (runtime.Object, bool, error) {
	return r.store.Update(ctx, name, objInfo, createValidation, updateValidation, false, options)
}

// GetResetFields returns the fields restored by the status strategy.
func (r *StatusREST[T]) GetResetFields() map[fieldpath.APIVersion]*fieldpath.Set {
	return r.store.GetResetFields()
}

// ConvertToTable uses the same table representation as the main resource.
func (r *StatusREST[T]) ConvertToTable(
	ctx context.Context,
	obj runtime.Object,
	options runtime.Object,
) (*metav1.Table, error) {
	return r.store.ConvertToTable(ctx, obj, options)
}
