package consumer

import (
	"fmt"

	"k8s.io/apimachinery/pkg/fields"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apiserver/pkg/registry/generic"
	genericregistry "k8s.io/apiserver/pkg/registry/generic/registry"
	"k8s.io/apiserver/pkg/registry/rest"
	"k8s.io/apiserver/pkg/storage"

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
		PredicateFunc:             matcher,
		DefaultQualifiedResource:  gatewayapi.Resource("consumers"),
		SingularQualifiedResource: gatewayapi.Resource("consumer"),
		CreateStrategy:            strategy,
		UpdateStrategy:            strategy,
		DeleteStrategy:            strategy,
		TableConvertor:            rest.NewDefaultTableConvertor(gatewayapi.Resource("consumers")),
	}

	options := &generic.StoreOptions{
		RESTOptions: optionsGetter,
		AttrFunc:    getAttrs,
	}
	if err := store.CompleteWithOptions(options); err != nil {
		return nil, fmt.Errorf("complete Consumer REST storage: %w", err)
	}

	return &REST{Store: store}, nil
}

func matcher(label labels.Selector, field fields.Selector) storage.SelectionPredicate {
	return storage.SelectionPredicate{
		Label:    label,
		Field:    field,
		GetAttrs: getAttrs,
	}
}

func getAttrs(obj runtime.Object) (labels.Set, fields.Set, error) {
	consumer, ok := obj.(*gatewayapi.Consumer)
	if !ok {
		return nil, nil, fmt.Errorf("expected *gateway.Consumer, got %T", obj)
	}

	return labels.Set(consumer.Labels), generic.ObjectMetaFieldsSet(&consumer.ObjectMeta, true), nil
}
