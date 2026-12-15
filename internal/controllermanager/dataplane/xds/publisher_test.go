package xds

import (
	"errors"
	"testing"

	cachev3 "github.com/envoyproxy/go-control-plane/pkg/cache/v3"
	resourcev3 "github.com/envoyproxy/go-control-plane/pkg/resource/v3"
	"google.golang.org/protobuf/proto"

	"github.com/lgc202/ingate/internal/controllermanager/dataplane"
	"github.com/lgc202/ingate/internal/pkg/aidataplane"
	aidataplanev1 "github.com/lgc202/ingate/internal/pkg/rpc/gen/aidataplane/v1"
)

func TestPlaintextADSOmitsHTTPSAndSecrets(t *testing.T) {
	publisher := NewPublisher("", "", nil)
	config := twoPortConfig()
	config.Listeners[0].Hosts[0].TLS = &dataplane.ListenerTLSSettings{
		Name:        "tls/dev/cert",
		Certificate: "test certificate",
		PrivateKey:  "test key",
	}
	httpErr, aiErr := publisher.PublishTopology(t.Context(), config, nil, nil)
	if httpErr != nil || aiErr != nil {
		t.Fatalf("PublishTopology() errors = %v / %v", httpErr, aiErr)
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

func TestPublishTopologyAttemptsAIProxyWhenEnvoyAIFails(t *testing.T) {
	publisher := NewPublisher("", "", nil)
	ai := emptyAIConfig()
	ai.Listeners = []aidataplane.Listener{{Port: 8080, Hosts: []aidataplane.Host{{
		Name:      "gateway/team-a/public/listener/api",
		MCPRoutes: []aidataplane.MCPRoute{{Path: "/mcp"}},
	}}}}

	httpErr, aiErr := publisher.PublishTopology(t.Context(), dataplane.Config{}, &ai, nil)
	if httpErr != nil {
		t.Fatalf("PublishTopology(HTTP empty) error = %v, want nil", httpErr)
	}

	if aiErr == nil {
		t.Error("PublishTopology(missing ingress socket) AI error = nil, want build error")
	}

	if !publisher.aiResources.initialized.Load() {
		t.Error("PublishTopology(Envoy AI build failure) did not install AI Proxy empty candidate")
	}
}

func TestPublishTopologyDoesNotRollBackEnvoyOnAIProxyBuildFailure(t *testing.T) {
	publisher := NewPublisher("", "", nil)
	ai := emptyAIConfig()
	invalid := map[string]dataplane.AIResource{
		"broken": failingAIResource{err: errors.New("compile failed")},
	}

	httpErr, aiErr := publisher.PublishTopology(t.Context(), dataplane.Config{}, &ai, invalid)
	if httpErr != nil {
		t.Fatalf("PublishTopology(HTTP empty) error = %v, want nil", httpErr)
	}

	if aiErr == nil {
		t.Error("PublishTopology(AI Proxy compile failure) AI error = nil, want compile error")
	}

	if err := publisher.envoy.CheckReady(); err != nil {
		t.Errorf("PublishTopology(AI Proxy build failure) lost valid Envoy candidate: %v", err)
	}

	if publisher.aiResources.initialized.Load() {
		t.Error("PublishTopology(AI Proxy build failure) initialized invalid AI Proxy cache")
	}

	httpErr, aiErr = publisher.PublishTopology(t.Context(), dataplane.Config{}, &ai, nil)
	if httpErr != nil || aiErr != nil {
		t.Fatalf("PublishTopology(valid retry) errors = %v / %v", httpErr, aiErr)
	}

	if err := publisher.checkReady(); err != nil {
		t.Errorf("checkReady(after valid retry) error = %v, want nil", err)
	}
}

func TestPlaintextPublicationPreservesReferencesAndOmitsCredentials(t *testing.T) {
	publisher := NewPublisher("", "", nil)
	resources := aiTestResources()
	const reference = "authentication/team-a/key"
	for _, resource := range resources {
		if rule := resource.GetModelRule(); rule != nil {
			rule.Outcome = &aidataplanev1.ModelRule_Targets{Targets: &aidataplanev1.ModelTargets{Targets: []*aidataplanev1.ModelTarget{{
				BindingName: "binding",
				Schema: &aidataplanev1.APISchema{
					Name:   aidataplanev1.APISchemaName_API_SCHEMA_NAME_OPENAI,
					Prefix: "/v1",
				},
				NetworkBackendName:   "team-a/backend",
				TargetName:           "ai/target/test",
				AuthenticationRef:    reference,
				AuthenticationHeader: "Authorization",
				AuthenticationPrefix: "Bearer ",
				Weight:               1,
			}}}}
		}
	}

	model := resources[1].GetModelRule()
	resources = append(resources, &aidataplanev1.Resource{
		Name: "mcp/team-a/tools",
		Payload: &aidataplanev1.Resource_McpRoute{McpRoute: &aidataplanev1.MCPRoute{
			Origin:    &aidataplanev1.Origin{Namespace: "team-a", Name: "tools", CreationTime: model.Origin.CreationTime},
			EntryRefs: model.EntryRefs,
			Path:      "/mcp",
			Targets: []*aidataplanev1.MCPTarget{{ToolPrefix: "target-0", Resolution: &aidataplanev1.MCPTarget_Endpoint{Endpoint: &aidataplanev1.MCPTargetEndpoint{
				NetworkBackendName: "team-a/backend", BackendPath: "/stream", TargetName: "ai/mcp-target/test",
				AuthenticationRef: reference, AuthenticationHeader: "X-API-Key", AuthenticationPrefix: "Token ",
			}}}},
		}},
	})
	resources = append(resources, &aidataplanev1.Resource{
		Name: reference,
		Payload: &aidataplanev1.Resource_Authentication{Authentication: &aidataplanev1.Authentication{
			ApiKey: "sk-example",
		}},
	})

	ai := emptyAIConfig()
	input := aiResourceMap(resources)
	httpErr, aiErr := publisher.PublishTopology(t.Context(), dataplane.Config{}, &ai, input)
	if httpErr != nil || aiErr != nil {
		t.Fatalf("publish plaintext configuration: %v / %v", httpErr, aiErr)
	}

	if _, exists := publisher.aiResources.cache.GetResources()[reference]; exists {
		t.Fatal("plaintext ADS cache contains a credential")
	}

	modelRules := 0
	for _, resource := range publisher.aiResources.cache.GetResources() {
		if targets := resource.(*aidataplanev1.Resource).GetModelRule().GetTargets().GetTargets(); len(targets) > 0 {
			modelRules++
			if targets[0].AuthenticationRef != reference {
				t.Error("plaintext publication removed the credential reference")
			}
		}
	}

	if modelRules == 0 {
		t.Fatal("plaintext publication lost all model rules")
	}

	mcp := publisher.aiResources.cache.GetResources()["mcp/team-a/tools"].(*aidataplanev1.Resource).GetMcpRoute().GetTargets()[0].GetEndpoint()
	if want := resources[len(resources)-2].GetMcpRoute().GetTargets()[0].GetEndpoint(); !proto.Equal(mcp, want) {
		t.Error("plaintext publication changed or dropped the MCP credential reference")
	}

	if _, exists := input[reference]; !exists {
		t.Error("publication mutated the caller's resource map")
	}
}
