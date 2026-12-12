package gateway

import (
	"context"

	apiequality "k8s.io/apimachinery/pkg/api/equality"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apiserver/pkg/storage/names"
	"sigs.k8s.io/structured-merge-diff/v6/fieldpath"

	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
)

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

func nextGeneration[S any](previous int64, oldSpec, newSpec S) int64 {
	if !apiequality.Semantic.DeepEqual(oldSpec, newSpec) {
		return previous + 1
	}

	return previous
}
