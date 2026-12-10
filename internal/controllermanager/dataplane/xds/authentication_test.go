package xds

import (
	"testing"

	"google.golang.org/protobuf/proto"

	aidataplanev1 "github.com/lgc202/ingate/api/aidataplane/v1"
)

func TestPlaintextPublicationPreservesReferencesAndOmitsCredentials(t *testing.T) {
	publisher := NewPublisher("", "", nil)
	resources := aiTestResources()
	const reference = "authentication/team-a/key"
	for _, resource := range resources {
		if rule := resource.GetModelRule(); rule != nil {
			rule.Outcome = &aidataplanev1.ModelRule_Target{Target: &aidataplanev1.ModelTarget{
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
			}}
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

	if err := publisher.PublishAI(t.Context(), emptyAIConfig(), resources); err != nil {
		t.Fatalf("publish plaintext configuration: %v", err)
	}

	if _, exists := publisher.aiResources.cache.GetResources()[reference]; exists {
		t.Fatal("plaintext ADS cache contains a credential")
	}

	modelRules := 0
	for _, resource := range publisher.aiResources.cache.GetResources() {
		if target := resource.(*aidataplanev1.Resource).GetModelRule().GetTarget(); target != nil {
			modelRules++
			if target.AuthenticationRef != reference {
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

	if resources[len(resources)-1].GetAuthentication() == nil {
		t.Error("publication mutated the caller's resource slice")
	}
}
