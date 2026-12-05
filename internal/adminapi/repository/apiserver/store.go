package apiserver

import (
	"fmt"

	clientset "github.com/lgc202/ingate/pkg/generated/clientset/versioned"
	gatewayclient "github.com/lgc202/ingate/pkg/generated/clientset/versioned/typed/gateway/v1alpha1"
	coreclient "k8s.io/client-go/kubernetes/typed/core/v1"
	"k8s.io/client-go/metadata"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
)

const userAgent = "ingate-admin-api"

// Store 持有 Admin API 访问声明式 API Server 的类型化客户端。
type Store struct {
	client   clientset.Interface
	core     coreclient.CoreV1Interface
	metadata metadata.Interface
}

// New 根据 kubeconfig 创建 Store；路径为空时使用集群内配置。
func New(kubeconfig string) (*Store, error) {
	config, err := loadConfig(kubeconfig)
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

	return &Store{client: client, core: core, metadata: meta}, nil
}

// Gateways 返回指定命名空间的 Gateway 资源客户端。
func (s *Store) Gateways(namespace string) gatewayclient.GatewayInterface {
	return s.client.GatewayV1alpha1().Gateways(namespace)
}

// HTTPRoutes 返回指定命名空间的 HTTPRoute 资源客户端。
func (s *Store) HTTPRoutes(namespace string) gatewayclient.HTTPRouteInterface {
	return s.client.GatewayV1alpha1().HTTPRoutes(namespace)
}

// Backends 返回指定命名空间的 Backend 资源客户端。
func (s *Store) Backends(namespace string) gatewayclient.BackendInterface {
	return s.client.GatewayV1alpha1().Backends(namespace)
}

// AIBackends 返回指定命名空间的 AIBackend 资源客户端。
func (s *Store) AIBackends(namespace string) gatewayclient.AIBackendInterface {
	return s.client.GatewayV1alpha1().AIBackends(namespace)
}

// ModelRoutes 返回指定命名空间的 ModelRoute 资源客户端。
func (s *Store) ModelRoutes(namespace string) gatewayclient.ModelRouteInterface {
	return s.client.GatewayV1alpha1().ModelRoutes(namespace)
}

// MCPRoutes 返回指定命名空间的 MCPRoute 资源客户端。
func (s *Store) MCPRoutes(namespace string) gatewayclient.MCPRouteInterface {
	return s.client.GatewayV1alpha1().MCPRoutes(namespace)
}

// BackendSecurityPolicies 返回指定 Namespace 的上游认证策略客户端。
func (s *Store) BackendSecurityPolicies(namespace string) gatewayclient.BackendSecurityPolicyInterface {
	return s.client.GatewayV1alpha1().BackendSecurityPolicies(namespace)
}

// Consumers 返回指定 Namespace 的调用方客户端。
func (s *Store) Consumers(namespace string) gatewayclient.ConsumerInterface {
	return s.client.GatewayV1alpha1().Consumers(namespace)
}

// ConsumerKeys 返回指定 Namespace 的下游调用密钥客户端。
func (s *Store) ConsumerKeys(namespace string) gatewayclient.ConsumerKeyInterface {
	return s.client.GatewayV1alpha1().ConsumerKeys(namespace)
}

// Namespaces 返回原生 Namespace 客户端。
func (s *Store) Namespaces() coreclient.NamespaceInterface {
	return s.core.Namespaces()
}

// Secrets 返回指定 Namespace 的原生 Secret 写入客户端。
func (s *Store) Secrets(namespace string) coreclient.SecretInterface {
	return s.core.Secrets(namespace)
}

// Metadata 返回原生元数据客户端，由资源门面选择资源与 Namespace。
func (s *Store) Metadata() metadata.Interface {
	return s.metadata
}

func loadConfig(kubeconfig string) (*rest.Config, error) {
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
