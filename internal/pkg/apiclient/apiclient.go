// Package apiclient 提供访问声明式 API Server 的客户端配置加载与类型化客户端构造。
package apiclient

import (
	"fmt"

	coreclient "k8s.io/client-go/kubernetes/typed/core/v1"
	"k8s.io/client-go/metadata"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"

	clientset "github.com/lgc202/ingate/pkg/generated/clientset/versioned"
	gatewayclient "github.com/lgc202/ingate/pkg/generated/clientset/versioned/typed/gateway/v1alpha1"
)

// Clients 持有访问声明式 API Server 所需的类型化客户端。
type Clients struct {
	Gateway  gatewayclient.GatewayV1alpha1Interface
	Core     coreclient.CoreV1Interface
	Metadata metadata.Interface
}

// New 根据 kubeconfig 与 userAgent 构造访问声明式 API Server 的类型化客户端集合。
// kubeconfig 为空时回退至集群内配置。
func New(kubeconfig, userAgent string) (*Clients, error) {
	config, err := LoadConfig("", kubeconfig, userAgent)
	if err != nil {
		return nil, err
	}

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

	return &Clients{
		Gateway:  client.GatewayV1alpha1(),
		Core:     core,
		Metadata: meta,
	}, nil
}

// LoadConfig 加载 API Server 的 REST 客户端配置并附加可选 User-Agent。
// masterURL 与 kubeconfig 均为空时回退至集群内配置。
func LoadConfig(masterURL, kubeconfig, userAgent string) (*rest.Config, error) {
	var (
		config *rest.Config
		err    error
	)

	if masterURL == "" && kubeconfig == "" {
		config, err = rest.InClusterConfig()
		if err != nil {
			return nil, fmt.Errorf("load in-cluster API server config: %w", err)
		}
	} else {
		config, err = clientcmd.BuildConfigFromFlags(masterURL, kubeconfig)
		if err != nil {
			return nil, fmt.Errorf("load API server config from %q: %w", kubeconfig, err)
		}
	}

	if userAgent != "" {
		config = rest.AddUserAgent(config, userAgent)
	}

	return config, nil
}
