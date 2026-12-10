// Package gateway 定义 Gateway 资源在 Generic API Server 中的操作语义。
package gateway

import (
	"context"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/util/validation/field"
	"k8s.io/apiserver/pkg/registry/rest"

	"github.com/lgc202/ingate/internal/apiserver/registry/gateway/resource"
	gatewayapi "github.com/lgc202/ingate/pkg/apis/gateway"
	gatewayvalidation "github.com/lgc202/ingate/pkg/apis/gateway/validation"
)

// Strategy defines the main Gateway resource behavior.
type Strategy struct {
	resource.MainStrategy
}

// StatusStrategy defines the Gateway status update behavior.
type StatusStrategy struct {
	resource.StatusStrategy
}

var (
	_ rest.RESTCreateStrategy  = Strategy{}
	_ rest.RESTUpdateStrategy  = Strategy{}
	_ rest.RESTDeleteStrategy  = Strategy{}
	_ rest.ResetFieldsStrategy = Strategy{}

	_ rest.RESTUpdateStrategy  = StatusStrategy{}
	_ rest.ResetFieldsStrategy = StatusStrategy{}
)

// NewStrategy 创建 Gateway 主资源的 REST Strategy。
func NewStrategy(typer runtime.ObjectTyper) Strategy {
	return Strategy{MainStrategy: resource.MainStrategy{Strategy: resource.NewStrategy(typer)}}
}

// NewStatusStrategy 创建 Gateway Status 子资源的 REST Strategy。
func NewStatusStrategy(typer runtime.ObjectTyper) StatusStrategy {
	return StatusStrategy{StatusStrategy: resource.StatusStrategy{Strategy: resource.NewStrategy(typer)}}
}

// PrepareForCreate 清空调用方提交的 Status，并初始化 Generation。
func (Strategy) PrepareForCreate(_ context.Context, obj runtime.Object) {
	gateway := obj.(*gatewayapi.Gateway)
	gateway.Status = gatewayapi.GatewayStatus{}
	gateway.Generation = 1
}

// Validate 校验待创建的 Gateway。
func (Strategy) Validate(_ context.Context, obj runtime.Object) field.ErrorList {
	return gatewayvalidation.ValidateGateway(obj.(*gatewayapi.Gateway))
}

// PrepareForUpdate 隔离 Status，并在 Spec 变化时递增 Generation。
func (Strategy) PrepareForUpdate(_ context.Context, obj, old runtime.Object) {
	next := obj.(*gatewayapi.Gateway)
	previous := old.(*gatewayapi.Gateway)

	next.Status = previous.Status
	next.Generation = resource.NextGeneration(previous.Generation, previous.Spec, next.Spec)
}

// ValidateUpdate 校验待更新的 Gateway。
func (Strategy) ValidateUpdate(_ context.Context, obj, old runtime.Object) field.ErrorList {
	return gatewayvalidation.ValidateGatewayUpdate(
		obj.(*gatewayapi.Gateway),
		old.(*gatewayapi.Gateway),
	)
}

// PrepareForUpdate 保留已有的 Spec 和非 Status 元数据。
func (StatusStrategy) PrepareForUpdate(_ context.Context, obj, old runtime.Object) {
	next := obj.(*gatewayapi.Gateway)
	previous := old.(*gatewayapi.Gateway)
	next.Spec = previous.Spec
	metav1.ResetObjectMetaForStatus(&next.ObjectMeta, &previous.ObjectMeta)
}

// ValidateUpdate 校验 Gateway Status 子资源更新。
func (StatusStrategy) ValidateUpdate(_ context.Context, obj, old runtime.Object) field.ErrorList {
	return gatewayvalidation.ValidateGatewayStatusUpdate(
		obj.(*gatewayapi.Gateway),
		old.(*gatewayapi.Gateway),
	)
}
