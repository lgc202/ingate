package resource

import (
	"context"

	apiequality "k8s.io/apimachinery/pkg/api/equality"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apiserver/pkg/storage/names"
	"sigs.k8s.io/structured-merge-diff/v6/fieldpath"

	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
)

// Strategy supplies shared behavior for namespace-scoped resources.
type Strategy struct {
	runtime.ObjectTyper
	names.NameGenerator
}

// MainStrategy protects status on the main resource of a resource with status.
type MainStrategy struct {
	Strategy
}

// StatusStrategy protects spec on the status subresource.
type StatusStrategy struct {
	Strategy
}

var (
	mainResetFields = map[fieldpath.APIVersion]*fieldpath.Set{
		fieldpath.APIVersion(gatewayv1alpha1.SchemeGroupVersion.String()): fieldpath.NewSet(fieldpath.MakePathOrDie("status")),
	}
	statusResetFields = map[fieldpath.APIVersion]*fieldpath.Set{
		fieldpath.APIVersion(gatewayv1alpha1.SchemeGroupVersion.String()): fieldpath.NewSet(fieldpath.MakePathOrDie("spec")),
	}
)

// NewStrategy creates the common namespaced strategy.
func NewStrategy(typer runtime.ObjectTyper) Strategy {
	return Strategy{ObjectTyper: typer, NameGenerator: names.SimpleNameGenerator}
}

// NamespaceScoped reports that the resource belongs to a namespace.
func (Strategy) NamespaceScoped() bool { return true }

// AllowCreateOnUpdate prevents writes to missing resources from creating them.
func (Strategy) AllowCreateOnUpdate(context.Context) bool { return false }

// AllowUnconditionalUpdate requires resourceVersion for updates.
func (Strategy) AllowUnconditionalUpdate(context.Context) bool { return false }

// Canonicalize leaves resource-specific normalization to the prepare methods.
func (Strategy) Canonicalize(runtime.Object) {}

// WarningsOnCreate returns no additional create warnings.
func (Strategy) WarningsOnCreate(context.Context, runtime.Object) []string { return nil }

// WarningsOnUpdate returns no additional update warnings.
func (Strategy) WarningsOnUpdate(context.Context, runtime.Object, runtime.Object) []string {
	return nil
}

// GetResetFields returns the read-only reset fields for the main resource.
func (MainStrategy) GetResetFields() map[fieldpath.APIVersion]*fieldpath.Set { return mainResetFields }

// GetResetFields returns the read-only reset fields for the status subresource.
func (StatusStrategy) GetResetFields() map[fieldpath.APIVersion]*fieldpath.Set {
	return statusResetFields
}

// NextGeneration increments the previous generation only if the spec changed.
func NextGeneration[T any](previous int64, oldSpec, newSpec T) int64 {
	if !apiequality.Semantic.DeepEqual(oldSpec, newSpec) {
		return previous + 1
	}

	return previous
}
