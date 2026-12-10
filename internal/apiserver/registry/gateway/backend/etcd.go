package backend

import (
	"fmt"

	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apiserver/pkg/registry/generic"
	genericregistry "k8s.io/apiserver/pkg/registry/generic/registry"
	"k8s.io/apiserver/pkg/registry/rest"

	"github.com/lgc202/ingate/internal/apiserver/registry/gateway/resource"
	gatewayapi "github.com/lgc202/ingate/pkg/apis/gateway"
)

var _ rest.StandardStorage = (*REST)(nil)

// REST 提供 Backend 主资源的标准存储操作。
type REST struct {
	*genericregistry.Store
}

// StatusREST 仅提供 Backend Status 的读取、更新和 Patch。
type StatusREST = resource.StatusREST[*gatewayapi.Backend]

// NewREST 创建 Backend 主资源及 Status 子资源的存储入口。
func NewREST(
	scheme *runtime.Scheme,
	optionsGetter generic.RESTOptionsGetter,
) (*REST, *StatusREST, error) {
	strategy := NewStrategy(scheme)
	newObject := func() *gatewayapi.Backend { return &gatewayapi.Backend{} }
	store := &genericregistry.Store{
		NewFunc: func() runtime.Object {
			return newObject()
		},
		NewListFunc: func() runtime.Object {
			return &gatewayapi.BackendList{}
		},
		DefaultQualifiedResource:  gatewayapi.Resource("backends"),
		SingularQualifiedResource: gatewayapi.Resource("backend"),
		CreateStrategy:            strategy,
		UpdateStrategy:            strategy,
		DeleteStrategy:            strategy,
		ResetFieldsStrategy:       strategy,
		TableConvertor:            rest.NewDefaultTableConvertor(gatewayapi.Resource("backends")),
	}

	// Backend 只有标准 metadata 筛选字段，属性和 Predicate 由 Store 按 Strategy 作用域完成。
	options := &generic.StoreOptions{RESTOptions: optionsGetter}
	if err := store.CompleteWithOptions(options); err != nil {
		return nil, nil, fmt.Errorf("complete Backend REST storage: %w", err)
	}

	status := resource.NewStatusREST(store, NewStatusStrategy(scheme), newObject)

	return &REST{Store: store}, status, nil
}
