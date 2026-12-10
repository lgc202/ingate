// Package consumerkey 定义 ConsumerKey 资源在 Generic API Server 中的操作语义。
package consumerkey

import (
	"context"

	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/util/validation/field"
	"k8s.io/apiserver/pkg/registry/rest"

	"github.com/lgc202/ingate/internal/apiserver/registry/gateway/resource"
	gatewayapi "github.com/lgc202/ingate/pkg/apis/gateway"
	gatewayvalidation "github.com/lgc202/ingate/pkg/apis/gateway/validation"
)

// Strategy defines the main ConsumerKey resource behavior.
type Strategy struct {
	resource.Strategy
}

var (
	_ rest.RESTCreateStrategy = Strategy{}
	_ rest.RESTUpdateStrategy = Strategy{}
	_ rest.RESTDeleteStrategy = Strategy{}
)

// NewStrategy 创建 ConsumerKey 主资源的 REST Strategy。
func NewStrategy(typer runtime.ObjectTyper) Strategy {
	return Strategy{Strategy: resource.NewStrategy(typer)}
}

// PrepareForCreate 初始化 Generation。
func (Strategy) PrepareForCreate(_ context.Context, obj runtime.Object) {
	key := obj.(*gatewayapi.ConsumerKey)
	key.Generation = 1
}

// Validate 校验待创建的 ConsumerKey。
func (Strategy) Validate(_ context.Context, obj runtime.Object) field.ErrorList {
	return gatewayvalidation.ValidateConsumerKey(obj.(*gatewayapi.ConsumerKey))
}

// PrepareForUpdate 在 Spec 变化时递增 Generation。
func (Strategy) PrepareForUpdate(_ context.Context, obj, old runtime.Object) {
	next := obj.(*gatewayapi.ConsumerKey)
	previous := old.(*gatewayapi.ConsumerKey)

	next.Generation = resource.NextGeneration(previous.Generation, previous.Spec, next.Spec)
}

// ValidateUpdate 校验待更新的 ConsumerKey 及其不可变字段。
func (Strategy) ValidateUpdate(_ context.Context, obj, old runtime.Object) field.ErrorList {
	return gatewayvalidation.ValidateConsumerKeyUpdate(
		obj.(*gatewayapi.ConsumerKey),
		old.(*gatewayapi.ConsumerKey),
	)
}
