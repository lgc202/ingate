package xds

import (
	"testing"

	cachev3 "github.com/envoyproxy/go-control-plane/pkg/cache/v3"
	resourcev3 "github.com/envoyproxy/go-control-plane/pkg/resource/v3"

	aidataplanev1 "github.com/lgc202/ingate/api/aidataplane/v1"
	"github.com/lgc202/ingate/internal/controllermanager/dataplane"
	"github.com/lgc202/ingate/internal/pkg/aidataplane"
)

func TestPlaintextADSOmitsHTTPSAndSecrets(t *testing.T) {
	publisher := NewPublisher("", "", nil)
	config := twoPortConfig()
	config.Listeners[0].Hosts[0].TLS = &dataplane.ListenerTLSSettings{
		Name: "tls/dev/cert", Certificate: "test certificate", PrivateKey: "test key",
	}
	if err := publisher.Publish(t.Context(), config); err != nil {
		t.Fatal(err)
	}

	cache := publisher.envoy.DiscoveryCache().(cachev3.SnapshotCache)
	snapshot, err := cache.GetSnapshot(sharedDataPlaneCluster)
	if err != nil {
		t.Fatal(err)
	}

	if len(snapshot.GetResources(resourcev3.ListenerType)) != 1 ||
		len(snapshot.GetResources(resourcev3.SecretType)) != 0 ||
		publisher.classify(resourcev3.SecretType, sharedDataPlaneCluster) != "" {
		t.Error("plaintext ADS must retain HTTP but publish neither an HTTPS listener nor its private key")
	}
}

func TestPublishAIAttemptsAIProxyWhenEnvoyBuildFails(t *testing.T) {
	publisher := NewPublisher("", "", nil)
	config := emptyAIConfig()
	config.Listeners = []aidataplane.Listener{{Port: 8080, Hosts: []aidataplane.Host{{
		Name: "gateway/team-a/public/listener/api", MCPRoutes: []aidataplane.MCPRoute{{Path: "/mcp"}},
	}}}}

	err := publisher.PublishAI(t.Context(), config, nil)
	if err == nil {
		t.Error("PublishAI(missing ingress socket) error = nil, want build error")
	}

	if !publisher.aiResources.initialized.Load() {
		t.Error("PublishAI(Envoy build failure) did not install AI Proxy empty candidate")
	}

	if err := publisher.envoy.CheckReady(); err == nil {
		t.Error("PublishAI(Envoy build failure) initialized invalid Envoy snapshot")
	}
}

func TestPublishAIDoesNotRollBackEnvoyOnAIProxyBuildFailure(t *testing.T) {
	publisher := NewPublisher("", "", nil)
	resource := aiTestResources()[0]
	resources := []*aidataplanev1.Resource{resource, resource}

	err := publisher.PublishAI(t.Context(), emptyAIConfig(), resources)
	if err == nil {
		t.Error("PublishAI(duplicate AI Proxy resource) error = nil, want duplicate resource error")
	}

	if err := publisher.envoy.CheckReady(); err != nil {
		t.Errorf("PublishAI(AI Proxy build failure) lost valid Envoy candidate: %v", err)
	}

	if publisher.aiResources.initialized.Load() {
		t.Error("PublishAI(AI Proxy build failure) initialized invalid AI Proxy cache")
	}

	if err := publisher.PublishAI(t.Context(), emptyAIConfig(), nil); err != nil {
		t.Fatalf("PublishAI(valid retry) error = %v", err)
	}

	if err := publisher.checkReady(); err != nil {
		t.Errorf("checkReady(after valid retry) error = %v, want nil", err)
	}
}
