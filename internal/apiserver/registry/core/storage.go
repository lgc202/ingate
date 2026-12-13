// Package core 安装原生 Namespace、ConfigMap 和 Secret 存储与 Core API Group；类型注册由 API Server 拥有。
package core

import (
	"fmt"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/serializer"
	"k8s.io/apiserver/pkg/registry/generic"
	"k8s.io/apiserver/pkg/registry/rest"
	genericapiserver "k8s.io/apiserver/pkg/server"
	configmapstorage "k8s.io/kubernetes/pkg/registry/core/configmap/storage"
	namespacestorage "k8s.io/kubernetes/pkg/registry/core/namespace/storage"
	secretstorage "k8s.io/kubernetes/pkg/registry/core/secret/storage"
)

// Install 创建并安装 core/v1 API Group；安装失败时回收已创建的存储资源。
func Install(
	server *genericapiserver.GenericAPIServer,
	scheme *runtime.Scheme,
	codecs serializer.CodecFactory,
	optionsGetter generic.RESTOptionsGetter,
) error {
	storage, err := NewStorage(optionsGetter)
	if err != nil {
		return fmt.Errorf("create core API group storage: %w", err)
	}

	apiGroupInfo := NewAPIGroupInfo(scheme, codecs, storage)
	if err := server.InstallLegacyAPIGroup(genericapiserver.DefaultLegacyAPIPrefix, &apiGroupInfo); err != nil {
		for _, resourceStorage := range storage {
			resourceStorage.Destroy()
		}

		return fmt.Errorf("install core API group: %w", err)
	}

	return nil
}

// NewAPIGroupInfo 构造 core/v1 的 APIGroupInfo，仅暴露已启用的核心存储映射。
func NewAPIGroupInfo(
	scheme *runtime.Scheme,
	codecs serializer.CodecFactory,
	storage map[string]rest.Storage,
) genericapiserver.APIGroupInfo {
	apiGroupInfo := genericapiserver.NewDefaultAPIGroupInfo(
		corev1.GroupName,
		scheme,
		runtime.NewParameterCodec(scheme),
		codecs,
	)
	apiGroupInfo.VersionedResourcesStorageMap[corev1.SchemeGroupVersion.Version] = storage

	return apiGroupInfo
}

// NewStorage 创建完整核心存储映射；Namespace 共享存储由主资源负责销毁。
func NewStorage(optionsGetter generic.RESTOptionsGetter) (map[string]rest.Storage, error) {
	namespaceREST, statusREST, finalizeREST, err := namespacestorage.NewREST(optionsGetter)
	if err != nil {
		return nil, fmt.Errorf("create Namespace REST storage: %w", err)
	}

	configMapREST, err := configmapstorage.NewREST(optionsGetter)
	if err != nil {
		namespaceREST.Destroy()
		return nil, fmt.Errorf("create ConfigMap REST storage: %w", err)
	}

	secretREST, err := secretstorage.NewREST(optionsGetter)
	if err != nil {
		configMapREST.Destroy()
		namespaceREST.Destroy()

		return nil, fmt.Errorf("create Secret REST storage: %w", err)
	}

	return map[string]rest.Storage{
		"namespaces":          namespaceREST,
		"namespaces/status":   statusREST,
		"namespaces/finalize": finalizeREST,
		"configmaps":          configMapREST,
		"secrets":             secretREST,
	}, nil
}
