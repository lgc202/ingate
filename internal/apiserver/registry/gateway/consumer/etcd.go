package consumer

import (
	"fmt"

	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apiserver/pkg/registry/generic"
	genericregistry "k8s.io/apiserver/pkg/registry/generic/registry"
	"k8s.io/apiserver/pkg/registry/rest"

	gatewayapi "github.com/lgc202/ingate/pkg/apis/gateway"
)

// REST 提供 Consumer 主资源的标准存储操作。
type REST struct {
	*genericregistry.Store
}

var _ rest.StandardStorage = &REST{}

// NewREST 创建 Consumer 主资源的存储入口。
func NewREST(
	scheme *runtime.Scheme,
	optionsGetter generic.RESTOptionsGetter,
) (*REST, error) {
	strategy := NewStrategy(scheme)
	store := &genericregistry.Store{
		NewFunc: func() runtime.Object {
			return &gatewayapi.Consumer{}
		},
		NewListFunc: func() runtime.Object {
			return &gatewayapi.ConsumerList{}
		},
		DefaultQualifiedResource:  gatewayapi.Resource("consumers"),
		SingularQualifiedResource: gatewayapi.Resource("consumer"),
		CreateStrategy:            strategy,
		UpdateStrategy:            strategy,
		DeleteStrategy:            strategy,
		TableConvertor:            rest.NewDefaultTableConvertor(gatewayapi.Resource("consumers")),
	}

	options := &generic.StoreOptions{RESTOptions: optionsGetter}
	if err := store.CompleteWithOptions(options); err != nil {
		return nil, fmt.Errorf("complete Consumer REST storage: %w", err)
	}

	return &REST{Store: store}, nil
}
