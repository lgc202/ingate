// Package gateway 将已实现的网关、模型和 MCP 资源注册到 Generic API Server 的 API Group。
package gateway

import (
	"fmt"

	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apiserver/pkg/registry/generic"
	"k8s.io/apiserver/pkg/registry/rest"

	aibackendstorage "github.com/lgc202/ingate/internal/apiserver/registry/gateway/aibackend"
	backendstorage "github.com/lgc202/ingate/internal/apiserver/registry/gateway/backend"
	consumerstorage "github.com/lgc202/ingate/internal/apiserver/registry/gateway/consumer"
	consumerkeystorage "github.com/lgc202/ingate/internal/apiserver/registry/gateway/consumerkey"
	gatewaystorage "github.com/lgc202/ingate/internal/apiserver/registry/gateway/gateway"
	routestorage "github.com/lgc202/ingate/internal/apiserver/registry/gateway/httproute"
	mcpbackendstorage "github.com/lgc202/ingate/internal/apiserver/registry/gateway/mcpbackend"
	mcproutestorage "github.com/lgc202/ingate/internal/apiserver/registry/gateway/mcproute"
	modelroutestorage "github.com/lgc202/ingate/internal/apiserver/registry/gateway/modelroute"
)

type storageFactory func(*runtime.Scheme, generic.RESTOptionsGetter) (rest.Storage, rest.Storage, error)

// NewStorage 创建 gateway.ingate.io API Group 中已实现资源的存储映射。
func NewStorage(
	scheme *runtime.Scheme,
	optionsGetter generic.RESTOptionsGetter,
) (_ map[string]rest.Storage, err error) {
	resources := []struct {
		name  string
		build storageFactory
	}{
		{"gateways", withStatus(gatewaystorage.NewREST)},
		{"httproutes", withStatus(routestorage.NewREST)},
		{"backends", withStatus(backendstorage.NewREST)},
		{"aibackends", withStatus(aibackendstorage.NewREST)},
		{"modelroutes", withStatus(modelroutestorage.NewREST)},
		{"mcproutes", withStatus(mcproutestorage.NewREST)},
		{"mcpbackends", withStatus(mcpbackendstorage.NewREST)},
		{"consumerkeys", withoutStatus(consumerkeystorage.NewREST)},
		{"consumers", withoutStatus(consumerstorage.NewREST)},
	}

	storage := make(map[string]rest.Storage, len(resources)*2)
	created := make([]rest.Storage, 0, len(resources))
	defer func() {
		if err != nil {
			for i := len(created) - 1; i >= 0; i-- {
				created[i].Destroy()
			}
		}
	}()

	for _, resource := range resources {
		main, status, err := resource.build(scheme, optionsGetter)
		if err != nil {
			return nil, fmt.Errorf("create %s REST storage: %w", resource.name, err)
		}

		created = append(created, main)
		storage[resource.name] = main
		if status != nil {
			storage[resource.name+"/status"] = status
		}
	}

	return storage, nil
}

func withStatus[T, S rest.Storage](build func(*runtime.Scheme, generic.RESTOptionsGetter) (T, S, error)) storageFactory {
	return func(scheme *runtime.Scheme, optionsGetter generic.RESTOptionsGetter) (rest.Storage, rest.Storage, error) {
		return build(scheme, optionsGetter)
	}
}

func withoutStatus[T rest.Storage](build func(*runtime.Scheme, generic.RESTOptionsGetter) (T, error)) storageFactory {
	return func(scheme *runtime.Scheme, optionsGetter generic.RESTOptionsGetter) (rest.Storage, rest.Storage, error) {
		main, err := build(scheme, optionsGetter)

		return main, nil, err
	}
}
