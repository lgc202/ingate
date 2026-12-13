// Package apiserver 通过 Kubernetes Generic API Server 提供原生核心资源和声明式网关资源 API。
//
// 启动与资源注册链路：
//
//	NewCommand() [options.go] -> Options.Config() -> Config.Complete().New() [server.go]
//	  ├─ newScheme() [server.go]                       注册 meta/core/gateway 类型
//	  ├─ newStorageFactory() [options.go]              配置 etcd 按资源编码与存储路由
//	  ├─ newNamespaceLifecycleInitializer() [admission.go] 注入本地 Loopback NamespaceLifecycle 准入
//	  ├─ core.Install() [registry/core/storage.go]     注册 core/v1 (Namespace, ConfigMap, Secret)
//	  └─ gateway.Install() [registry/gateway/]         注册 gateway.ingate.io/v1alpha1 (9 类网关资源)
package apiserver

import (
	"errors"
	"fmt"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	genericapiserver "k8s.io/apiserver/pkg/server"
	"k8s.io/klog/v2"
	coreinstall "k8s.io/kubernetes/pkg/apis/core/install"

	coreregistry "github.com/lgc202/ingate/internal/apiserver/registry/core"
	gatewayregistry "github.com/lgc202/ingate/internal/apiserver/registry/gateway"
	gatewayinstall "github.com/lgc202/ingate/pkg/apis/gateway/install"
)

// Server 保存组装完成、尚未运行的 Generic API Server。
type Server struct {
	GenericAPIServer *genericapiserver.GenericAPIServer
}

// New 组装 Generic API Server 并安装核心组和 Gateway API Group，但不启动服务。
func (c completedConfig) New() (*Server, error) {
	genericServer, err := c.genericConfig.New(
		componentName,
		genericapiserver.NewEmptyDelegate(),
	)
	if err != nil {
		// Generic Server 尚未创建成功，不能依赖它的 Destroy 回调清理本地工厂。
		if c.namespaceInitializer != nil {
			c.namespaceInitializer.informers.Shutdown()
		}

		return nil, errors.Join(
			fmt.Errorf("create generic API server: %w", err),
			closeSecureServing(c.genericConfig.SecureServing),
		)
	}

	// Run 正常关闭 HTTP Listener；在 API 安装失败、运行失败或重复 Destroy 时，
	// 仍由框架同一个销毁入口回收。原生 Listener 的重复 Close 被视为已完成清理。
	genericServer.RegisterDestroyFunc(func() {
		if err := closeSecureServing(c.genericConfig.SecureServing); err != nil {
			klog.Background().Error(err, "Failed to close API server listener")
		}
	})

	if c.namespaceInitializer != nil {
		// 接管工厂清理：安装失败时 Destroy 立即释放；正常退出时框架先取消 Hook
		// 的 Context，再调用 Destroy，Shutdown 在此等待 Informer 工作协程结束。
		genericServer.RegisterDestroyFunc(c.namespaceInitializer.informers.Shutdown)
	}

	server := &Server{GenericAPIServer: genericServer}
	if err := coreregistry.Install(
		server.GenericAPIServer,
		c.scheme,
		c.codecs,
		c.genericConfig.RESTOptionsGetter,
	); err != nil {
		server.GenericAPIServer.Destroy()
		return nil, err
	}

	if err := gatewayregistry.Install(
		server.GenericAPIServer,
		c.scheme,
		c.codecs,
		c.genericConfig.RESTOptionsGetter,
	); err != nil {
		server.GenericAPIServer.Destroy()
		return nil, err
	}

	return server, nil
}

func newScheme() (*runtime.Scheme, error) {
	scheme := runtime.NewScheme()

	if err := metav1.AddMetaToScheme(scheme); err != nil {
		return nil, fmt.Errorf("register meta.k8s.io/v1 types: %w", err)
	}

	metav1.AddToGroupVersion(scheme, metav1.SchemeGroupVersion)

	// 上游原生存储需要其核心内部类型、转换及默认值；类型注册不安装 REST API。
	// 原生 Strategy 使用上游内置 Scheme，业务类型仍只注册到本实例。
	coreinstall.Install(scheme)

	if err := gatewayinstall.Install(scheme); err != nil {
		return nil, fmt.Errorf("register Gateway API types: %w", err)
	}

	return scheme, nil
}
