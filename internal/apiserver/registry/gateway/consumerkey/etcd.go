package consumerkey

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

// REST 提供 ConsumerKey 主资源的标准存储操作。
type REST struct {
	*genericregistry.Store
}

var _ rest.StandardStorage = &REST{}

// NewREST 创建 ConsumerKey 主资源的存储入口。
func NewREST(
	scheme *runtime.Scheme,
	optionsGetter generic.RESTOptionsGetter,
) (*REST, error) {
	strategy := NewStrategy(scheme)
	store := &genericregistry.Store{
		NewFunc: func() runtime.Object {
			return &gatewayapi.ConsumerKey{}
		},
		NewListFunc: func() runtime.Object {
			return &gatewayapi.ConsumerKeyList{}
		},
		PredicateFunc:             matcher,
		DefaultQualifiedResource:  gatewayapi.Resource("consumerkeys"),
		SingularQualifiedResource: gatewayapi.Resource("consumerkey"),
		CreateStrategy:            strategy,
		UpdateStrategy:            strategy,
		DeleteStrategy:            strategy,
		TableConvertor:            rest.NewDefaultTableConvertor(gatewayapi.Resource("consumerkeys")),
	}

	options := &generic.StoreOptions{
		RESTOptions: optionsGetter,
		AttrFunc:    getAttrs,
	}
	if err := store.CompleteWithOptions(options); err != nil {
		return nil, fmt.Errorf("complete ConsumerKey REST storage: %w", err)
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
	key, ok := obj.(*gatewayapi.ConsumerKey)
	if !ok {
		return nil, nil, fmt.Errorf("expected *gateway.ConsumerKey, got %T", obj)
	}

	selectable := generic.ObjectMetaFieldsSet(&key.ObjectMeta, true)
	selectable["spec.consumerName"] = key.Spec.ConsumerName
	if len(key.OwnerReferences) == 1 {
		selectable["metadata.ownerReferences.uid"] = string(key.OwnerReferences[0].UID)
	}

	return labels.Set(key.Labels), selectable, nil
}
