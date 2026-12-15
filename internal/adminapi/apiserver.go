package adminapi

import (
	"fmt"

	coreclient "k8s.io/client-go/kubernetes/typed/core/v1"
	"k8s.io/client-go/metadata"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"

	clientset "github.com/lgc202/ingate/pkg/generated/clientset/versioned"
	gatewayclient "github.com/lgc202/ingate/pkg/generated/clientset/versioned/typed/gateway/v1alpha1"
)

const apiServerUserAgent = "ingate-admin-api"

type apiServerClients struct {
	gateway  gatewayclient.GatewayV1alpha1Interface
	core     coreclient.CoreV1Interface
	metadata metadata.Interface
}

func openAPIServer(kubeconfig string) (*apiServerClients, error) {
	config, err := loadAPIServerConfig(kubeconfig)
	if err != nil {
		return nil, err
	}

	config = rest.AddUserAgent(config, apiServerUserAgent)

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

	return &apiServerClients{
		gateway:  client.GatewayV1alpha1(),
		core:     core,
		metadata: meta,
	}, nil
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
