// Package consumerkey 定义 ConsumerKey 资源在 Generic API Server 中的操作语义。
package consumerkey

import (
	"context"

	apiequality "k8s.io/apimachinery/pkg/api/equality"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/util/validation/field"
	"k8s.io/apiserver/pkg/registry/rest"
	"k8s.io/apiserver/pkg/storage/names"

	gatewayapi "github.com/lgc202/ingate/pkg/apis/gateway"
	gatewayvalidation "github.com/lgc202/ingate/pkg/apis/gateway/validation"
)

type strategy struct {
	runtime.ObjectTyper
	names.NameGenerator
}

var (
	_ rest.RESTCreateStrategy = strategy{}
	_ rest.RESTUpdateStrategy = strategy{}
	_ rest.RESTDeleteStrategy = strategy{}
)

// NewStrategy 创建 ConsumerKey 主资源的 REST Strategy。
func NewStrategy(typer runtime.ObjectTyper) strategy {
	return strategy{
		ObjectTyper:   typer,
		NameGenerator: names.SimpleNameGenerator,
	}
}

// NamespaceScoped 表示 ConsumerKey 是命名空间级资源。
func (strategy) NamespaceScoped() bool {
	return true
}

// PrepareForCreate 初始化 Generation。
func (strategy) PrepareForCreate(_ context.Context, obj runtime.Object) {
	key := obj.(*gatewayapi.ConsumerKey)
	key.Generation = 1
}

// Validate 校验待创建的 ConsumerKey。
func (strategy) Validate(_ context.Context, obj runtime.Object) field.ErrorList {
	return gatewayvalidation.ValidateConsumerKey(obj.(*gatewayapi.ConsumerKey))
}

// WarningsOnCreate 返回创建 ConsumerKey 时的警告。
func (strategy) WarningsOnCreate(_ context.Context, _ runtime.Object) []string {
	return nil
}

// Canonicalize 保留显式配置，不改写哈希或模型白名单。
func (strategy) Canonicalize(_ runtime.Object) {}

// AllowCreateOnUpdate 禁止通过 Update 创建 ConsumerKey。
func (strategy) AllowCreateOnUpdate(_ context.Context) bool {
	return false
}

// PrepareForUpdate 在 Spec 变化时递增 Generation。
func (strategy) PrepareForUpdate(_ context.Context, obj, old runtime.Object) {
	next := obj.(*gatewayapi.ConsumerKey)
	previous := old.(*gatewayapi.ConsumerKey)

	next.Generation = previous.Generation
	if !apiequality.Semantic.DeepEqual(next.Spec, previous.Spec) {
		next.Generation++
	}
}

// ValidateUpdate 校验待更新的 ConsumerKey 及其不可变字段。
func (strategy) ValidateUpdate(_ context.Context, obj, old runtime.Object) field.ErrorList {
	return gatewayvalidation.ValidateConsumerKeyUpdate(
		obj.(*gatewayapi.ConsumerKey),
		old.(*gatewayapi.ConsumerKey),
	)
}

// WarningsOnUpdate 返回更新 ConsumerKey 时的警告。
func (strategy) WarningsOnUpdate(_ context.Context, _, _ runtime.Object) []string {
	return nil
}

// AllowUnconditionalUpdate 要求 ConsumerKey 更新携带 resourceVersion。
func (strategy) AllowUnconditionalUpdate(_ context.Context) bool {
	return false
}
