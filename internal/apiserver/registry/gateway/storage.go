// Package gateway 将已实现的网关、模型和 MCP 资源注册到 Generic API Server 的 API Group。
package gateway

import (
	"fmt"
	"slices"

	"k8s.io/apimachinery/pkg/fields"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/serializer"
	"k8s.io/apimachinery/pkg/util/validation/field"
	"k8s.io/apiserver/pkg/registry/generic"
	genericregistry "k8s.io/apiserver/pkg/registry/generic/registry"
	"k8s.io/apiserver/pkg/registry/rest"
	genericapiserver "k8s.io/apiserver/pkg/server"
	"k8s.io/apiserver/pkg/storage"

	gatewayapi "github.com/lgc202/ingate/pkg/apis/gateway"
	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
	gatewayvalidation "github.com/lgc202/ingate/pkg/apis/gateway/validation"
)

type crudStrategy interface {
	rest.RESTCreateStrategy
	rest.RESTUpdateStrategy
	rest.RESTDeleteStrategy
}

type gatewayObjectPtr[T any] interface {
	*T
	gatewayObject
}

type runtimeObjectPtr[L any] interface {
	*L
	runtime.Object
}

type statusResourceConfig[T, L, Spec, Status any, PT gatewayObjectPtr[T], PL runtimeObjectPtr[L]] struct {
	Plural               string
	Singular             string
	Spec                 func(PT) *Spec
	Status               func(PT) *Status
	Prepare              func(PT)
	Validate             func(PT) field.ErrorList
	ValidateUpdate       func(PT, PT) field.ErrorList
	ValidateStatusUpdate func(PT, PT) field.ErrorList
}

type specResourceConfig[T, L, Spec any, PT gatewayObjectPtr[T], PL runtimeObjectPtr[L]] struct {
	Plural         string
	Singular       string
	Spec           func(PT) *Spec
	Validate       func(PT) field.ErrorList
	ValidateUpdate func(PT, PT) field.ErrorList
	Attrs          storage.AttrFunc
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

// negotiatedSerializer 保留上游版本转换和流式编码，仅排除自定义业务类型未实现的 Protobuf。
type negotiatedSerializer struct {
	serializer.CodecFactory
}

func (s negotiatedSerializer) SupportedMediaTypes() []runtime.SerializerInfo {
	return slices.DeleteFunc(slices.Clone(s.CodecFactory.SupportedMediaTypes()), func(info runtime.SerializerInfo) bool {
		return info.MediaType == runtime.ContentTypeProtobuf
	})
}

// Install 创建并安装 gateway.ingate.io API Group；安装失败时回收已创建的存储资源。
func Install(
	server *genericapiserver.GenericAPIServer,
	scheme *runtime.Scheme,
	codecs serializer.CodecFactory,
	optionsGetter generic.RESTOptionsGetter,
) error {
	storage, err := NewStorage(scheme, optionsGetter)
	if err != nil {
		return fmt.Errorf("create %s API group storage: %w", gatewayapi.GroupName, err)
	}

	apiGroupInfo := NewAPIGroupInfo(scheme, codecs, storage)
	if err := server.InstallAPIGroup(&apiGroupInfo); err != nil {
		for _, resourceStorage := range storage {
			resourceStorage.Destroy()
		}

		return fmt.Errorf("install %s API group: %w", gatewayapi.GroupName, err)
	}

	return nil
}

// NewAPIGroupInfo 构造 gateway.ingate.io 的 APIGroupInfo，使用排除 Protobuf 的协商编码器。
func NewAPIGroupInfo(
	scheme *runtime.Scheme,
	codecs serializer.CodecFactory,
	storage map[string]rest.Storage,
) genericapiserver.APIGroupInfo {
	apiGroupInfo := genericapiserver.NewDefaultAPIGroupInfo(
		gatewayapi.GroupName,
		scheme,
		runtime.NewParameterCodec(scheme),
		codecs,
	)
	apiGroupInfo.NegotiatedSerializer = negotiatedSerializer{CodecFactory: codecs}
	apiGroupInfo.VersionedResourcesStorageMap[gatewayv1alpha1.Version] = storage

	return apiGroupInfo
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
		registerStatusResource(main, status, statusResourceConfig[gatewayapi.Gateway, gatewayapi.GatewayList, gatewayapi.GatewaySpec, gatewayapi.GatewayStatus, *gatewayapi.Gateway, *gatewayapi.GatewayList]{
			Plural:               "gateways",
			Singular:             "gateway",
			Spec:                 func(o *gatewayapi.Gateway) *gatewayapi.GatewaySpec { return &o.Spec },
			Status:               func(o *gatewayapi.Gateway) *gatewayapi.GatewayStatus { return &o.Status },
			Validate:             gatewayvalidation.ValidateGateway,
			ValidateUpdate:       gatewayvalidation.ValidateGatewayUpdate,
			ValidateStatusUpdate: gatewayvalidation.ValidateGatewayStatusUpdate,
		}),
		registerStatusResource(main, status, statusResourceConfig[gatewayapi.HTTPRoute, gatewayapi.HTTPRouteList, gatewayapi.HTTPRouteSpec, gatewayapi.HTTPRouteStatus, *gatewayapi.HTTPRoute, *gatewayapi.HTTPRouteList]{
			Plural:               "httproutes",
			Singular:             "httproute",
			Spec:                 func(o *gatewayapi.HTTPRoute) *gatewayapi.HTTPRouteSpec { return &o.Spec },
			Status:               func(o *gatewayapi.HTTPRoute) *gatewayapi.HTTPRouteStatus { return &o.Status },
			Validate:             gatewayvalidation.ValidateHTTPRoute,
			ValidateUpdate:       gatewayvalidation.ValidateHTTPRouteUpdate,
			ValidateStatusUpdate: gatewayvalidation.ValidateHTTPRouteStatusUpdate,
		}),
		registerStatusResource(main, status, statusResourceConfig[gatewayapi.Backend, gatewayapi.BackendList, gatewayapi.BackendSpec, gatewayapi.BackendStatus, *gatewayapi.Backend, *gatewayapi.BackendList]{
			Plural:               "backends",
			Singular:             "backend",
			Spec:                 func(o *gatewayapi.Backend) *gatewayapi.BackendSpec { return &o.Spec },
			Status:               func(o *gatewayapi.Backend) *gatewayapi.BackendStatus { return &o.Status },
			Prepare:              sortBackendEndpoints,
			Validate:             gatewayvalidation.ValidateBackend,
			ValidateUpdate:       gatewayvalidation.ValidateBackendUpdate,
			ValidateStatusUpdate: gatewayvalidation.ValidateBackendStatusUpdate,
		}),
		registerStatusResource(main, status, statusResourceConfig[gatewayapi.AIBackend, gatewayapi.AIBackendList, gatewayapi.AIBackendSpec, gatewayapi.AIBackendStatus, *gatewayapi.AIBackend, *gatewayapi.AIBackendList]{
			Plural:               "aibackends",
			Singular:             "aibackend",
			Spec:                 func(o *gatewayapi.AIBackend) *gatewayapi.AIBackendSpec { return &o.Spec },
			Status:               func(o *gatewayapi.AIBackend) *gatewayapi.AIBackendStatus { return &o.Status },
			Validate:             gatewayvalidation.ValidateAIBackend,
			ValidateUpdate:       gatewayvalidation.ValidateAIBackendUpdate,
			ValidateStatusUpdate: gatewayvalidation.ValidateAIBackendStatusUpdate,
		}),
		registerStatusResource(main, status, statusResourceConfig[gatewayapi.ModelRoute, gatewayapi.ModelRouteList, gatewayapi.ModelRouteSpec, gatewayapi.ModelRouteStatus, *gatewayapi.ModelRoute, *gatewayapi.ModelRouteList]{
			Plural:               "modelroutes",
			Singular:             "modelroute",
			Spec:                 func(o *gatewayapi.ModelRoute) *gatewayapi.ModelRouteSpec { return &o.Spec },
			Status:               func(o *gatewayapi.ModelRoute) *gatewayapi.ModelRouteStatus { return &o.Status },
			Validate:             gatewayvalidation.ValidateModelRoute,
			ValidateUpdate:       gatewayvalidation.ValidateModelRouteUpdate,
			ValidateStatusUpdate: gatewayvalidation.ValidateModelRouteStatusUpdate,
		}),
		registerStatusResource(main, status, statusResourceConfig[gatewayapi.MCPRoute, gatewayapi.MCPRouteList, gatewayapi.MCPRouteSpec, gatewayapi.MCPRouteStatus, *gatewayapi.MCPRoute, *gatewayapi.MCPRouteList]{
			Plural:               "mcproutes",
			Singular:             "mcproute",
			Spec:                 func(o *gatewayapi.MCPRoute) *gatewayapi.MCPRouteSpec { return &o.Spec },
			Status:               func(o *gatewayapi.MCPRoute) *gatewayapi.MCPRouteStatus { return &o.Status },
			Validate:             gatewayvalidation.ValidateMCPRoute,
			ValidateUpdate:       gatewayvalidation.ValidateMCPRouteUpdate,
			ValidateStatusUpdate: gatewayvalidation.ValidateMCPRouteStatusUpdate,
		}),
		registerStatusResource(main, status, statusResourceConfig[gatewayapi.MCPBackend, gatewayapi.MCPBackendList, gatewayapi.MCPBackendSpec, gatewayapi.MCPBackendStatus, *gatewayapi.MCPBackend, *gatewayapi.MCPBackendList]{
			Plural:               "mcpbackends",
			Singular:             "mcpbackend",
			Spec:                 func(o *gatewayapi.MCPBackend) *gatewayapi.MCPBackendSpec { return &o.Spec },
			Status:               func(o *gatewayapi.MCPBackend) *gatewayapi.MCPBackendStatus { return &o.Status },
			Validate:             gatewayvalidation.ValidateMCPBackend,
			ValidateUpdate:       gatewayvalidation.ValidateMCPBackendUpdate,
			ValidateStatusUpdate: gatewayvalidation.ValidateMCPBackendStatusUpdate,
		}),
		registerSpecResource(base, specResourceConfig[gatewayapi.ConsumerKey, gatewayapi.ConsumerKeyList, gatewayapi.ConsumerKeySpec, *gatewayapi.ConsumerKey, *gatewayapi.ConsumerKeyList]{
			Plural:         "consumerkeys",
			Singular:       "consumerkey",
			Spec:           func(o *gatewayapi.ConsumerKey) *gatewayapi.ConsumerKeySpec { return &o.Spec },
			Validate:       gatewayvalidation.ValidateConsumerKey,
			ValidateUpdate: gatewayvalidation.ValidateConsumerKeyUpdate,
			Attrs:          consumerKeyAttrs,
		}),
		registerSpecResource(base, specResourceConfig[gatewayapi.Consumer, gatewayapi.ConsumerList, gatewayapi.ConsumerSpec, *gatewayapi.Consumer, *gatewayapi.ConsumerList]{
			Plural:         "consumers",
			Singular:       "consumer",
			Spec:           func(o *gatewayapi.Consumer) *gatewayapi.ConsumerSpec { return &o.Spec },
			Validate:       gatewayvalidation.ValidateConsumer,
			ValidateUpdate: gatewayvalidation.ValidateConsumerUpdate,
		}),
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

func registerStatusResource[T, L, Spec, Status any, PT gatewayObjectPtr[T], PL runtimeObjectPtr[L]](
	main mainStrategy,
	status statusStrategy,
	cfg statusResourceConfig[T, L, Spec, Status, PT, PL],
) resourceRegistration {
	return resourceRegistration{
		plural:   cfg.Plural,
		singular: cfg.Singular,
		newObj:   func() runtime.Object { return PT(new(T)) },
		newList:  func() runtime.Object { return PL(new(L)) },
		strategy: mainResourceStrategy[PT, Spec, Status]{
			mainStrategy:   main,
			specOf:         cfg.Spec,
			statusOf:       cfg.Status,
			prepare:        cfg.Prepare,
			validate:       cfg.Validate,
			validateUpdate: cfg.ValidateUpdate,
		},
		status: subresourceStatusStrategy[PT, Spec]{
			statusStrategy: status,
			specOf:         cfg.Spec,
			validateUpdate: cfg.ValidateStatusUpdate,
		},
	}
}

func registerSpecResource[T, L, Spec any, PT gatewayObjectPtr[T], PL runtimeObjectPtr[L]](
	base baseStrategy,
	cfg specResourceConfig[T, L, Spec, PT, PL],
) resourceRegistration {
	return resourceRegistration{
		plural:   cfg.Plural,
		singular: cfg.Singular,
		newObj:   func() runtime.Object { return PT(new(T)) },
		newList:  func() runtime.Object { return PL(new(L)) },
		strategy: specStrategy[PT, Spec]{
			baseStrategy:   base,
			specOf:         cfg.Spec,
			validate:       cfg.Validate,
			validateUpdate: cfg.ValidateUpdate,
		},
		attrs: cfg.Attrs,
	}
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
