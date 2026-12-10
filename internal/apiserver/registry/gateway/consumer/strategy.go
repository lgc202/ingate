// Package consumer 定义 Consumer 资源在 Generic API Server 中的操作语义。
package consumer

import (
	"context"

	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/util/validation/field"
	"k8s.io/apiserver/pkg/registry/rest"

	"github.com/lgc202/ingate/internal/apiserver/registry/gateway/resource"
	gatewayapi "github.com/lgc202/ingate/pkg/apis/gateway"
	gatewayvalidation "github.com/lgc202/ingate/pkg/apis/gateway/validation"
)

// Strategy defines the main Consumer resource behavior.
type Strategy struct {
	resource.Strategy
}

var (
	_ rest.RESTCreateStrategy = Strategy{}
	_ rest.RESTUpdateStrategy = Strategy{}
	_ rest.RESTDeleteStrategy = Strategy{}
)

// NewStrategy 创建 Consumer 主资源的 REST Strategy。
func NewStrategy(typer runtime.ObjectTyper) Strategy {
	return Strategy{Strategy: resource.NewStrategy(typer)}
}

// PrepareForCreate 初始化 Generation。
func (Strategy) PrepareForCreate(_ context.Context, obj runtime.Object) {
	consumer := obj.(*gatewayapi.Consumer)
	consumer.Generation = 1
}

// Validate 校验待创建的 Consumer。
func (Strategy) Validate(_ context.Context, obj runtime.Object) field.ErrorList {
	return gatewayvalidation.ValidateConsumer(obj.(*gatewayapi.Consumer))
}

// PrepareForUpdate 在 Spec 变化时递增 Generation。
func (Strategy) PrepareForUpdate(_ context.Context, obj, old runtime.Object) {
	next := obj.(*gatewayapi.Consumer)
	previous := old.(*gatewayapi.Consumer)

	next.Generation = resource.NextGeneration(previous.Generation, previous.Spec, next.Spec)
}

// ValidateUpdate 校验待更新的 Consumer。
func (Strategy) ValidateUpdate(_ context.Context, obj, old runtime.Object) field.ErrorList {
	return gatewayvalidation.ValidateConsumerUpdate(
		obj.(*gatewayapi.Consumer),
		old.(*gatewayapi.Consumer),
	)
}

// AllowUnconditionalUpdate 要求 Consumer 更新携带 resourceVersion。
func (Strategy) AllowUnconditionalUpdate(_ context.Context) bool {
	return false
}
