package gateway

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

// REST 提供 Gateway 主资源的标准存储操作。
type REST struct {
	*genericregistry.Store
}

// StatusREST 仅提供 Gateway Status 的读取、更新和 Patch。
type StatusREST = resource.StatusREST[*gatewayapi.Gateway]

// NewREST 创建 Gateway 主资源及 Status 子资源的存储入口。
func NewREST(
	scheme *runtime.Scheme,
	optionsGetter generic.RESTOptionsGetter,
) (*REST, *StatusREST, error) {
	strategy := NewStrategy(scheme)
	newObject := func() *gatewayapi.Gateway { return &gatewayapi.Gateway{} }
	store := &genericregistry.Store{
		NewFunc: func() runtime.Object {
			return newObject()
		},
		NewListFunc: func() runtime.Object {
			return &gatewayapi.GatewayList{}
		},
		DefaultQualifiedResource:  gatewayapi.Resource("gateways"),
		SingularQualifiedResource: gatewayapi.Resource("gateway"),
		CreateStrategy:            strategy,
		UpdateStrategy:            strategy,
		DeleteStrategy:            strategy,
		ResetFieldsStrategy:       strategy,
		TableConvertor:            rest.NewDefaultTableConvertor(gatewayapi.Resource("gateways")),
	}

	options := &generic.StoreOptions{RESTOptions: optionsGetter}
	if err := store.CompleteWithOptions(options); err != nil {
		return nil, nil, fmt.Errorf("complete Gateway REST storage: %w", err)
	}

	status := resource.NewStatusREST(store, NewStatusStrategy(scheme), newObject)

	return &REST{Store: store}, status, nil
}
