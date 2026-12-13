// Package store 封装 Admin API 对 API Server、PostgreSQL、Redis 和 ClickHouse 的持久化访问。
package store

import (
	"fmt"

	coreclient "k8s.io/client-go/kubernetes/typed/core/v1"
	"k8s.io/client-go/metadata"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"

	clientset "github.com/lgc202/ingate/pkg/generated/clientset/versioned"
	gatewayclient "github.com/lgc202/ingate/pkg/generated/clientset/versioned/typed/gateway/v1alpha1"
)

const userAgent = "ingate-admin-api"

// APIServer 持有访问声明式 API Server 的类型化客户端。
type APIServer struct {
	client   clientset.Interface
	core     coreclient.CoreV1Interface
	metadata metadata.Interface
}

// NewAPIServer 根据 kubeconfig 创建 API Server 客户端；路径为空时使用集群内配置。
func NewAPIServer(kubeconfig string) (*APIServer, error) {
	config, err := loadAPIServerConfig(kubeconfig)
	if err != nil {
		return nil, err
	}

	config = rest.AddUserAgent(config, userAgent)

	client, err := clientset.NewForConfig(config)
	if err != nil {
		return nil, fmt.Errorf("create API server client: %w", err)
	}

	core, err := coreclient.NewForConfig(config)
	if err != nil {
		return nil, fmt.Errorf("create core API client: %w", err)
	}

	meta, err := metadata.NewForConfig(config)
	if err != nil {
		return nil, fmt.Errorf("create API metadata client: %w", err)
	}

	return &APIServer{client: client, core: core, metadata: meta}, nil
}

// Gateway 返回 gateway.ingate.io/v1alpha1 客户端。
func (a *APIServer) Gateway() gatewayclient.GatewayV1alpha1Interface {
	return a.client.GatewayV1alpha1()
}

// Core 返回原生 CoreV1 客户端。
func (a *APIServer) Core() coreclient.CoreV1Interface {
	return a.core
}

// Metadata 返回原生元数据客户端。
func (a *APIServer) Metadata() metadata.Interface {
	return a.metadata
}

func loadAPIServerConfig(kubeconfig string) (*rest.Config, error) {
	if kubeconfig == "" {
		config, err := rest.InClusterConfig()
		if err != nil {
			return nil, fmt.Errorf("load in-cluster API server config: %w", err)
		}

		return config, nil
	}

	config, err := clientcmd.BuildConfigFromFlags("", kubeconfig)
	if err != nil {
		return nil, fmt.Errorf("load API server config from %q: %w", kubeconfig, err)
	}

	return config, nil
}
