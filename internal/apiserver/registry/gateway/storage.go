// Package gateway 将已实现的网关、模型和 MCP 资源注册到 Generic API Server 的 API Group。
package gateway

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

type crudStrategy interface {
	rest.RESTCreateStrategy
	rest.RESTUpdateStrategy
	rest.RESTDeleteStrategy
}

type resourceRegistration struct {
	plural   string
	singular string
	newObj   func() runtime.Object
	newList  func() runtime.Object
	strategy crudStrategy
	status   statusUpdateStrategy
	attrs    storage.AttrFunc
}

// NewStorage 创建 gateway.ingate.io API Group 中已实现资源的存储映射。
func NewStorage(
	scheme *runtime.Scheme,
	optionsGetter generic.RESTOptionsGetter,
) (_ map[string]rest.Storage, err error) {
	base := newBaseStrategy(scheme)
	main := mainStrategy{baseStrategy: base}
	status := statusStrategy{baseStrategy: base}

	registrations := []resourceRegistration{
		{
			plural: "gateways", singular: "gateway",
			newObj:   func() runtime.Object { return &gatewayapi.Gateway{} },
			newList:  func() runtime.Object { return &gatewayapi.GatewayList{} },
			strategy: gatewayStrategy{main}, status: gatewayStatusStrategy{status},
		},
		{
			plural: "httproutes", singular: "httproute",
			newObj:   func() runtime.Object { return &gatewayapi.HTTPRoute{} },
			newList:  func() runtime.Object { return &gatewayapi.HTTPRouteList{} },
			strategy: httpRouteStrategy{main}, status: httpRouteStatusStrategy{status},
		},
		{
			plural: "backends", singular: "backend",
			newObj:   func() runtime.Object { return &gatewayapi.Backend{} },
			newList:  func() runtime.Object { return &gatewayapi.BackendList{} },
			strategy: backendStrategy{main}, status: backendStatusStrategy{status},
		},
		{
			plural: "aibackends", singular: "aibackend",
			newObj:   func() runtime.Object { return &gatewayapi.AIBackend{} },
			newList:  func() runtime.Object { return &gatewayapi.AIBackendList{} },
			strategy: aiBackendStrategy{main}, status: aiBackendStatusStrategy{status},
		},
		{
			plural: "modelroutes", singular: "modelroute",
			newObj:   func() runtime.Object { return &gatewayapi.ModelRoute{} },
			newList:  func() runtime.Object { return &gatewayapi.ModelRouteList{} },
			strategy: modelRouteStrategy{main}, status: modelRouteStatusStrategy{status},
		},
		{
			plural: "mcproutes", singular: "mcproute",
			newObj:   func() runtime.Object { return &gatewayapi.MCPRoute{} },
			newList:  func() runtime.Object { return &gatewayapi.MCPRouteList{} },
			strategy: mcpRouteStrategy{main}, status: mcpRouteStatusStrategy{status},
		},
		{
			plural: "mcpbackends", singular: "mcpbackend",
			newObj:   func() runtime.Object { return &gatewayapi.MCPBackend{} },
			newList:  func() runtime.Object { return &gatewayapi.MCPBackendList{} },
			strategy: mcpBackendStrategy{main}, status: mcpBackendStatusStrategy{status},
		},
		{
			plural: "consumerkeys", singular: "consumerkey",
			newObj:   func() runtime.Object { return &gatewayapi.ConsumerKey{} },
			newList:  func() runtime.Object { return &gatewayapi.ConsumerKeyList{} },
			strategy: consumerKeyStrategy{base},
			attrs:    consumerKeyAttrs,
		},
		{
			plural: "consumers", singular: "consumer",
			newObj:   func() runtime.Object { return &gatewayapi.Consumer{} },
			newList:  func() runtime.Object { return &gatewayapi.ConsumerList{} },
			strategy: consumerStrategy{base},
		},
	}

	stores := make(map[string]rest.Storage, len(registrations)*2)
	created := make([]rest.Storage, 0, len(registrations))
	defer func() {
		if err != nil {
			for i := len(created) - 1; i >= 0; i-- {
				created[i].Destroy()
			}
		}
	}()

	for _, reg := range registrations {
		store, err := buildStore(reg, optionsGetter)
		if err != nil {
			return nil, fmt.Errorf("create %s REST storage: %w", reg.plural, err)
		}

		created = append(created, store)
		stores[reg.plural] = store
		if reg.status != nil {
			stores[reg.plural+"/status"] = newStatusREST(store, reg.status, reg.newObj)
		}
	}

	return stores, nil
}

func buildStore(reg resourceRegistration, optionsGetter generic.RESTOptionsGetter) (*genericregistry.Store, error) {
	store := &genericregistry.Store{
		NewFunc:                   reg.newObj,
		NewListFunc:               reg.newList,
		DefaultQualifiedResource:  gatewayapi.Resource(reg.plural),
		SingularQualifiedResource: gatewayapi.Resource(reg.singular),
		CreateStrategy:            reg.strategy,
		UpdateStrategy:            reg.strategy,
		DeleteStrategy:            reg.strategy,
		TableConvertor:            rest.NewDefaultTableConvertor(gatewayapi.Resource(reg.plural)),
	}
	if reset, ok := reg.strategy.(rest.ResetFieldsStrategy); ok {
		store.ResetFieldsStrategy = reset
	}

	options := &generic.StoreOptions{RESTOptions: optionsGetter}
	if reg.attrs != nil {
		store.PredicateFunc = func(label labels.Selector, field fields.Selector) storage.SelectionPredicate {
			return storage.SelectionPredicate{Label: label, Field: field, GetAttrs: reg.attrs}
		}
		options.AttrFunc = reg.attrs
	}

	if err := store.CompleteWithOptions(options); err != nil {
		return nil, err
	}

	return store, nil
}
