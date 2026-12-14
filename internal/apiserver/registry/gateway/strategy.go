package gateway

import (
	"cmp"
	"context"
	"fmt"
	"slices"

	apiequality "k8s.io/apimachinery/pkg/api/equality"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/fields"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/util/validation/field"
	"k8s.io/apiserver/pkg/registry/generic"
	"k8s.io/apiserver/pkg/storage/names"
	"sigs.k8s.io/structured-merge-diff/v6/fieldpath"

	gatewayapi "github.com/lgc202/ingate/pkg/apis/gateway"
	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
)

type gatewayObject interface {
	runtime.Object
	metav1.Object
}

type baseStrategy struct {
	runtime.ObjectTyper
	names.NameGenerator
}

type mainStrategy struct {
	baseStrategy
}

type statusStrategy struct {
	baseStrategy
}

// specStrategy 为不带 /status 子资源的领域对象提供统一的 Create/Update/Delete 策略。
type specStrategy[T gatewayObject, Spec any] struct {
	baseStrategy
	specOf         func(T) *Spec
	validate       func(T) field.ErrorList
	validateUpdate func(T, T) field.ErrorList
}

// mainResourceStrategy 为带 /status 子资源的主对象提供统一策略，写主资源时保护 status 不被覆盖。
type mainResourceStrategy[T gatewayObject, Spec, Status any] struct {
	mainStrategy
	specOf         func(T) *Spec
	statusOf       func(T) *Status
	prepare        func(T)
	validate       func(T) field.ErrorList
	validateUpdate func(T, T) field.ErrorList
}

// subresourceStatusStrategy 为 /status 子资源提供统一策略，写状态时保护 spec 和非状态元数据不被覆盖。
type subresourceStatusStrategy[T gatewayObject, Spec any] struct {
	statusStrategy
	specOf         func(T) *Spec
	validateUpdate func(T, T) field.ErrorList
}

var (
	mainResetFields = map[fieldpath.APIVersion]*fieldpath.Set{
		fieldpath.APIVersion(gatewayv1alpha1.SchemeGroupVersion.String()): fieldpath.NewSet(fieldpath.MakePathOrDie("status")),
	}
	statusResetFields = map[fieldpath.APIVersion]*fieldpath.Set{
		fieldpath.APIVersion(gatewayv1alpha1.SchemeGroupVersion.String()): fieldpath.NewSet(fieldpath.MakePathOrDie("spec")),
	}
)

func newBaseStrategy(typer runtime.ObjectTyper) baseStrategy {
	return baseStrategy{ObjectTyper: typer, NameGenerator: names.SimpleNameGenerator}
}

func (baseStrategy) NamespaceScoped() bool                                     { return true }
func (baseStrategy) AllowCreateOnUpdate(context.Context) bool                  { return false }
func (baseStrategy) AllowUnconditionalUpdate(context.Context) bool             { return false }
func (baseStrategy) Canonicalize(runtime.Object)                               {}
func (baseStrategy) WarningsOnCreate(context.Context, runtime.Object) []string { return nil }
func (baseStrategy) WarningsOnUpdate(context.Context, runtime.Object, runtime.Object) []string {
	return nil
}

func (mainStrategy) GetResetFields() map[fieldpath.APIVersion]*fieldpath.Set {
	return mainResetFields
}

func (statusStrategy) GetResetFields() map[fieldpath.APIVersion]*fieldpath.Set {
	return statusResetFields
}

func (s specStrategy[T, Spec]) PrepareForCreate(_ context.Context, obj runtime.Object) {
	obj.(T).SetGeneration(1)
}

func (s specStrategy[T, Spec]) PrepareForUpdate(_ context.Context, obj, old runtime.Object) {
	next, prev := obj.(T), old.(T)
	next.SetGeneration(nextGeneration(prev.GetGeneration(), *s.specOf(prev), *s.specOf(next)))
}

func (s specStrategy[T, Spec]) Validate(_ context.Context, obj runtime.Object) field.ErrorList {
	return s.validate(obj.(T))
}

func (s specStrategy[T, Spec]) ValidateUpdate(_ context.Context, obj, old runtime.Object) field.ErrorList {
	return s.validateUpdate(obj.(T), old.(T))
}

func (s mainResourceStrategy[T, Spec, Status]) PrepareForCreate(_ context.Context, obj runtime.Object) {
	o := obj.(T)
	if s.prepare != nil {
		s.prepare(o)
	}

	var zero Status
	*s.statusOf(o) = zero
	o.SetGeneration(1)
}

func (s mainResourceStrategy[T, Spec, Status]) PrepareForUpdate(_ context.Context, obj, old runtime.Object) {
	next, prev := obj.(T), old.(T)
	if s.prepare != nil {
		s.prepare(next)
	}

	*s.statusOf(next) = *s.statusOf(prev)
	next.SetGeneration(nextGeneration(prev.GetGeneration(), *s.specOf(prev), *s.specOf(next)))
}

func (s mainResourceStrategy[T, Spec, Status]) Validate(_ context.Context, obj runtime.Object) field.ErrorList {
	return s.validate(obj.(T))
}

func (s mainResourceStrategy[T, Spec, Status]) ValidateUpdate(_ context.Context, obj, old runtime.Object) field.ErrorList {
	return s.validateUpdate(obj.(T), old.(T))
}

func (s subresourceStatusStrategy[T, Spec]) PrepareForUpdate(_ context.Context, obj, old runtime.Object) {
	next, prev := obj.(T), old.(T)
	*s.specOf(next) = *s.specOf(prev)
	metav1.ResetObjectMetaForStatus(next, prev)
}

func (s subresourceStatusStrategy[T, Spec]) ValidateUpdate(_ context.Context, obj, old runtime.Object) field.ErrorList {
	return s.validateUpdate(obj.(T), old.(T))
}

func nextGeneration[S any](previous int64, oldSpec, newSpec S) int64 {
	if !apiequality.Semantic.DeepEqual(oldSpec, newSpec) {
		return previous + 1
	}

	return previous
}

func sortBackendEndpoints(backend *gatewayapi.Backend) {
	slices.SortFunc(backend.Spec.Endpoints, func(a, b gatewayapi.Endpoint) int {
		if order := cmp.Compare(a.Address, b.Address); order != 0 {
			return order
		}

		return cmp.Compare(a.Port, b.Port)
	})
}

func consumerKeyAttrs(obj runtime.Object) (labels.Set, fields.Set, error) {
	key, ok := obj.(*gatewayapi.ConsumerKey)
	if !ok {
		return nil, nil, fmt.Errorf("expected *gateway.ConsumerKey, got %T", obj)
	}

	selectable := generic.ObjectMetaFieldsSet(&key.ObjectMeta, true)
	selectable["spec.consumerName"] = key.Spec.ConsumerName
	if len(key.OwnerReferences) == 1 {
		selectable["metadata.ownerReferences.uid"] = string(key.OwnerReferences[0].UID)
	}

	return labels.Set(key.Labels), selectable, nil
}
