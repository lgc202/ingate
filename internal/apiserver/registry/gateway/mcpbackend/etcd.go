package mcpbackend

import (
	"fmt"

	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apiserver/pkg/registry/generic"
	genericregistry "k8s.io/apiserver/pkg/registry/generic/registry"
	"k8s.io/apiserver/pkg/registry/rest"

	"github.com/lgc202/ingate/internal/apiserver/registry/gateway/resource"
	gatewayapi "github.com/lgc202/ingate/pkg/apis/gateway"
)

// REST 提供 MCPBackend 主资源的标准存储操作。
type REST struct {
	*genericregistry.Store
}

// StatusREST 仅提供 MCPBackend Status 的读取、更新和 Patch。
type StatusREST = resource.StatusREST[*gatewayapi.MCPBackend]

var _ rest.StandardStorage = (*REST)(nil)

// NewREST 创建 MCPBackend 主资源及 Status 子资源的存储入口。
func NewREST(
	scheme *runtime.Scheme,
	optionsGetter generic.RESTOptionsGetter,
) (*REST, *StatusREST, error) {
	strategy := NewStrategy(scheme)
	newObject := func() *gatewayapi.MCPBackend { return &gatewayapi.MCPBackend{} }
	store := &genericregistry.Store{
		NewFunc: func() runtime.Object {
			return newObject()
		},
		NewListFunc: func() runtime.Object {
			return &gatewayapi.MCPBackendList{}
		},
		DefaultQualifiedResource:  gatewayapi.Resource("mcpbackends"),
		SingularQualifiedResource: gatewayapi.Resource("mcpbackend"),
		CreateStrategy:            strategy,
		UpdateStrategy:            strategy,
		DeleteStrategy:            strategy,
		ResetFieldsStrategy:       strategy,
		TableConvertor:            rest.NewDefaultTableConvertor(gatewayapi.Resource("mcpbackends")),
	}

	options := &generic.StoreOptions{RESTOptions: optionsGetter}
	if err := store.CompleteWithOptions(options); err != nil {
		return nil, nil, fmt.Errorf("complete MCPBackend REST storage: %w", err)
	}

	status := resource.NewStatusREST(store, NewStatusStrategy(scheme), newObject)

	return &REST{Store: store}, status, nil
}
