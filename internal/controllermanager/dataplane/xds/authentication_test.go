package xds

import (
	"testing"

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
				NetworkBackendName: "team-a/backend",
				TargetName:         "ai/target/test",
				AuthenticationRef:  reference,
			}}
		}
	}

	resources = append(resources, &aidataplanev1.Resource{
		Name: reference,
		Payload: &aidataplanev1.Resource_Authentication{Authentication: &aidataplanev1.Authentication{
			ApiKey: "sk-example",
		}},
	})

	if err := publisher.PublishAI(t.Context(), emptyAIConfig(), resources); err != nil {
		t.Fatalf("publish plaintext configuration: %v", err)
	}

	if _, exists := publisher.aiResources.resources[reference]; exists {
		t.Fatal("plaintext ADS cache contains a credential")
	}

	modelRules := 0
	for _, resource := range publisher.aiResources.resources {
		if target := resource.GetModelRule().GetTarget(); target != nil {
			modelRules++
			if target.AuthenticationRef != reference {
				t.Error("plaintext publication removed the credential reference")
			}
		}
	}

	if modelRules == 0 {
		t.Fatal("plaintext publication lost all model rules")
	}

	if resources[len(resources)-1].GetAuthentication() == nil {
		t.Error("publication mutated the caller's resource slice")
	}
}
