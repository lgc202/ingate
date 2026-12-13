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
		registerStatusResource(
			main, status, "gateways", "gateway",
			func() *gatewayapi.Gateway { return &gatewayapi.Gateway{} },
			func() runtime.Object { return &gatewayapi.GatewayList{} },
			func(o *gatewayapi.Gateway) *gatewayapi.GatewaySpec { return &o.Spec },
			func(o *gatewayapi.Gateway) { o.Status = gatewayapi.GatewayStatus{} },
			func(dst, src *gatewayapi.Gateway) { dst.Status = src.Status },
			nil,
			gatewayvalidation.ValidateGateway, gatewayvalidation.ValidateGatewayUpdate, gatewayvalidation.ValidateGatewayStatusUpdate,
		),
		registerStatusResource(
			main, status, "httproutes", "httproute",
			func() *gatewayapi.HTTPRoute { return &gatewayapi.HTTPRoute{} },
			func() runtime.Object { return &gatewayapi.HTTPRouteList{} },
			func(o *gatewayapi.HTTPRoute) *gatewayapi.HTTPRouteSpec { return &o.Spec },
			func(o *gatewayapi.HTTPRoute) { o.Status = gatewayapi.HTTPRouteStatus{} },
			func(dst, src *gatewayapi.HTTPRoute) { dst.Status = src.Status },
			nil,
			gatewayvalidation.ValidateHTTPRoute, gatewayvalidation.ValidateHTTPRouteUpdate, gatewayvalidation.ValidateHTTPRouteStatusUpdate,
		),
		registerStatusResource(
			main, status, "backends", "backend",
			func() *gatewayapi.Backend { return &gatewayapi.Backend{} },
			func() runtime.Object { return &gatewayapi.BackendList{} },
			func(o *gatewayapi.Backend) *gatewayapi.BackendSpec { return &o.Spec },
			func(o *gatewayapi.Backend) { o.Status = gatewayapi.BackendStatus{} },
			func(dst, src *gatewayapi.Backend) { dst.Status = src.Status },
			sortBackendEndpoints,
			gatewayvalidation.ValidateBackend, gatewayvalidation.ValidateBackendUpdate, gatewayvalidation.ValidateBackendStatusUpdate,
		),
		registerStatusResource(
			main, status, "aibackends", "aibackend",
			func() *gatewayapi.AIBackend { return &gatewayapi.AIBackend{} },
			func() runtime.Object { return &gatewayapi.AIBackendList{} },
			func(o *gatewayapi.AIBackend) *gatewayapi.AIBackendSpec { return &o.Spec },
			func(o *gatewayapi.AIBackend) { o.Status = gatewayapi.AIBackendStatus{} },
			func(dst, src *gatewayapi.AIBackend) { dst.Status = src.Status },
			nil,
			gatewayvalidation.ValidateAIBackend, gatewayvalidation.ValidateAIBackendUpdate, gatewayvalidation.ValidateAIBackendStatusUpdate,
		),
		registerStatusResource(
			main, status, "modelroutes", "modelroute",
			func() *gatewayapi.ModelRoute { return &gatewayapi.ModelRoute{} },
			func() runtime.Object { return &gatewayapi.ModelRouteList{} },
			func(o *gatewayapi.ModelRoute) *gatewayapi.ModelRouteSpec { return &o.Spec },
			func(o *gatewayapi.ModelRoute) { o.Status = gatewayapi.ModelRouteStatus{} },
			func(dst, src *gatewayapi.ModelRoute) { dst.Status = src.Status },
			nil,
			gatewayvalidation.ValidateModelRoute, gatewayvalidation.ValidateModelRouteUpdate, gatewayvalidation.ValidateModelRouteStatusUpdate,
		),
		registerStatusResource(
			main, status, "mcproutes", "mcproute",
			func() *gatewayapi.MCPRoute { return &gatewayapi.MCPRoute{} },
			func() runtime.Object { return &gatewayapi.MCPRouteList{} },
			func(o *gatewayapi.MCPRoute) *gatewayapi.MCPRouteSpec { return &o.Spec },
			func(o *gatewayapi.MCPRoute) { o.Status = gatewayapi.MCPRouteStatus{} },
			func(dst, src *gatewayapi.MCPRoute) { dst.Status = src.Status },
			nil,
			gatewayvalidation.ValidateMCPRoute, gatewayvalidation.ValidateMCPRouteUpdate, gatewayvalidation.ValidateMCPRouteStatusUpdate,
		),
		registerStatusResource(
			main, status, "mcpbackends", "mcpbackend",
			func() *gatewayapi.MCPBackend { return &gatewayapi.MCPBackend{} },
			func() runtime.Object { return &gatewayapi.MCPBackendList{} },
			func(o *gatewayapi.MCPBackend) *gatewayapi.MCPBackendSpec { return &o.Spec },
			func(o *gatewayapi.MCPBackend) { o.Status = gatewayapi.MCPBackendStatus{} },
			func(dst, src *gatewayapi.MCPBackend) { dst.Status = src.Status },
			nil,
			gatewayvalidation.ValidateMCPBackend, gatewayvalidation.ValidateMCPBackendUpdate, gatewayvalidation.ValidateMCPBackendStatusUpdate,
		),
		registerSpecResource(
			base, "consumerkeys", "consumerkey",
			func() *gatewayapi.ConsumerKey { return &gatewayapi.ConsumerKey{} },
			func() runtime.Object { return &gatewayapi.ConsumerKeyList{} },
			func(o *gatewayapi.ConsumerKey) *gatewayapi.ConsumerKeySpec { return &o.Spec },
			gatewayvalidation.ValidateConsumerKey, gatewayvalidation.ValidateConsumerKeyUpdate,
			consumerKeyAttrs,
		),
		registerSpecResource(
			base, "consumers", "consumer",
			func() *gatewayapi.Consumer { return &gatewayapi.Consumer{} },
			func() runtime.Object { return &gatewayapi.ConsumerList{} },
			func(o *gatewayapi.Consumer) *gatewayapi.ConsumerSpec { return &o.Spec },
			gatewayvalidation.ValidateConsumer, gatewayvalidation.ValidateConsumerUpdate,
			nil,
		),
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

func registerStatusResource[T gatewayObject, Spec any](
	main mainStrategy,
	status statusStrategy,
	plural, singular string,
	newObj func() T,
	newList func() runtime.Object,
	specOf func(T) *Spec,
	clearStatus func(T),
	copyStatus func(dst, src T),
	prepare func(T),
	validate func(T) field.ErrorList,
	validateUpdate func(T, T) field.ErrorList,
	validateStatus func(T, T) field.ErrorList,
) resourceRegistration {
	return resourceRegistration{
		plural:   plural,
		singular: singular,
		newObj:   func() runtime.Object { return newObj() },
		newList:  newList,
		strategy: mainResourceStrategy[T, Spec]{
			mainStrategy:   main,
			specOf:         specOf,
			clearStatus:    clearStatus,
			copyStatus:     copyStatus,
			prepare:        prepare,
			validate:       validate,
			validateUpdate: validateUpdate,
		},
		status: subresourceStatusStrategy[T, Spec]{
			statusStrategy: status,
			specOf:         specOf,
			validateUpdate: validateStatus,
		},
	}
}

func registerSpecResource[T gatewayObject, Spec any](
	base baseStrategy,
	plural, singular string,
	newObj func() T,
	newList func() runtime.Object,
	specOf func(T) *Spec,
	validate func(T) field.ErrorList,
	validateUpdate func(T, T) field.ErrorList,
	attrs storage.AttrFunc,
) resourceRegistration {
	return resourceRegistration{
		plural:   plural,
		singular: singular,
		newObj:   func() runtime.Object { return newObj() },
		newList:  newList,
		strategy: specStrategy[T, Spec]{
			baseStrategy:   base,
			specOf:         specOf,
			validate:       validate,
			validateUpdate: validateUpdate,
		},
		attrs: attrs,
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
