package aidataplane_test

import (
	"errors"
	"strings"
	"testing"

	"buf.build/go/protovalidate"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/anypb"
	"google.golang.org/protobuf/types/known/emptypb"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lgc202/ingate/internal/pkg/aidataplane"
	aidataplanev1 "github.com/lgc202/ingate/internal/pkg/rpc/gen/aidataplane/v1"
)

func TestResourcePayloadRoundTrip(t *testing.T) {
	resource := &aidataplanev1.Resource{
		Name: "entry/8080/gateway/team-a/public/listener/api",
		Payload: &aidataplanev1.Resource_Entry{Entry: &aidataplanev1.Entry{
			Port: 8080, HostName: "gateway/team-a/public/listener/api",
		}},
	}

	if err := protovalidate.Validate(resource); err != nil {
		t.Fatalf("Validate(entry) error = %v, want nil", err)
	}

	encoded, err := anypb.New(resource)
	if err != nil {
		t.Fatalf("anypb.New(entry) error = %v, want nil", err)
	}

	if encoded.TypeUrl != aidataplane.ResourceType {
		t.Errorf("anypb.New(entry).TypeUrl = %q, want %q", encoded.TypeUrl, aidataplane.ResourceType)
	}

	var decoded aidataplanev1.Resource
	if err := encoded.UnmarshalTo(&decoded); err != nil {
		t.Fatalf("UnmarshalTo(entry) error = %v, want nil", err)
	}

	if !proto.Equal(resource, &decoded) {
		t.Errorf("UnmarshalTo(entry) = %v, want %v", &decoded, resource)
	}
}

func TestResourceStructuralConstraints(t *testing.T) {
	ref := &aidataplanev1.EntryReference{Port: 8080, HostName: "gateway/team-a/public/listener/api"}
	origin := &aidataplanev1.Origin{Namespace: "team-a", Name: "coding", CreationTime: timestamppb.Now()}
	rule := &aidataplanev1.ModelRule{
		EntryRefs: []*aidataplanev1.EntryReference{ref}, Origin: origin,
		Matches: []*aidataplanev1.ModelMatch{{Condition: &aidataplanev1.ModelMatch_All{All: &emptypb.Empty{}}}},
		Outcome: &aidataplanev1.ModelRule_Unavailable{Unavailable: &emptypb.Empty{}},
	}
	mcp := &aidataplanev1.MCPRoute{
		EntryRefs: []*aidataplanev1.EntryReference{ref}, Origin: origin, Path: "/mcp",
		Targets: []*aidataplanev1.MCPTarget{{ToolPrefix: "tools", Resolution: &aidataplanev1.MCPTarget_Unavailable{Unavailable: &emptypb.Empty{}}}},
	}
	missingPrefix := proto.CloneOf(mcp)
	missingPrefix.Targets[0].ToolPrefix = ""

	tests := []struct {
		name    string
		message proto.Message
		wantErr bool
	}{
		{name: "unavailable_catch_all", message: rule},
		{name: "unavailable_mcp", message: mcp},
		{name: "single_mcp_target_without_prefix", message: missingPrefix, wantErr: true},
		{name: "no_resource_payload", message: &aidataplanev1.Resource{Name: "missing"}, wantErr: true},
		{name: "empty_resource_name", message: &aidataplanev1.Resource{Payload: &aidataplanev1.Resource_ModelRule{ModelRule: rule}}, wantErr: true},
		{name: "invalid_port", message: &aidataplanev1.Entry{Port: 65536, HostName: "entry"}, wantErr: true},
		{name: "no_entry_refs", message: &aidataplanev1.ModelRule{Origin: origin, Matches: rule.Matches, Outcome: rule.Outcome}, wantErr: true},
		{name: "no_model_outcome", message: &aidataplanev1.ModelRule{Origin: origin, EntryRefs: rule.EntryRefs, Matches: rule.Matches}, wantErr: true},
		{name: "nil_model_targets", message: &aidataplanev1.ModelRule{Origin: origin, EntryRefs: rule.EntryRefs, Matches: rule.Matches, Outcome: &aidataplanev1.ModelRule_Targets{}}, wantErr: true},
		{name: "empty_model_targets", message: &aidataplanev1.ModelRule{Origin: origin, EntryRefs: rule.EntryRefs, Matches: rule.Matches, Outcome: &aidataplanev1.ModelRule_Targets{Targets: &aidataplanev1.ModelTargets{}}}, wantErr: true},
		{name: "zero_weight_model_target", message: &aidataplanev1.ModelTarget{
			BindingName: "provider", Schema: &aidataplanev1.APISchema{Name: aidataplanev1.APISchemaName_API_SCHEMA_NAME_OPENAI, Prefix: "/v1"},
			NetworkBackendName: "network", TargetName: "target", Weight: 0,
		}, wantErr: true},
		{name: "priority_out_of_range", message: &aidataplanev1.ModelTarget{
			BindingName: "provider", Schema: &aidataplanev1.APISchema{Name: aidataplanev1.APISchemaName_API_SCHEMA_NAME_OPENAI, Prefix: "/v1"},
			NetworkBackendName: "network", TargetName: "target", Weight: 1, Priority: 11,
		}, wantErr: true},
		{name: "no_model_condition", message: &aidataplanev1.ModelMatch{}, wantErr: true},
		{name: "empty_exact_model", message: &aidataplanev1.ModelMatch{Condition: &aidataplanev1.ModelMatch_Exact{}}, wantErr: true},
		{name: "no_mcp_targets", message: &aidataplanev1.MCPRoute{Origin: origin, EntryRefs: mcp.EntryRefs, Path: "/mcp"}, wantErr: true},
		{name: "relative_mcp_path", message: &aidataplanev1.MCPRoute{Origin: origin, EntryRefs: mcp.EntryRefs, Path: "mcp", Targets: mcp.Targets}, wantErr: true},
		{name: "unknown_schema", message: &aidataplanev1.APISchema{Name: 7, Prefix: "/v1"}, wantErr: true},
		{name: "unspecified_schema", message: &aidataplanev1.APISchema{Prefix: "/v1"}, wantErr: true},
		{name: "relative_schema_prefix", message: &aidataplanev1.APISchema{Name: aidataplanev1.APISchemaName_API_SCHEMA_NAME_OPENAI, Prefix: "v1"}, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := protovalidate.Validate(tt.message)

			if (err != nil) != tt.wantErr {
				t.Errorf("Validate(%v) error = %v, want error presence %t", tt.message, err, tt.wantErr)
			}
		})
	}
}

func TestTargetAuthenticationContract(t *testing.T) {
	const validRef = "authentication/team-a/provider.key"
	for _, tt := range []struct {
		name, ref, header, prefix string
		wantErr                   bool
	}{
		{name: "anonymous"},
		{name: "bearer", ref: validRef, header: "Authorization", prefix: "Bearer "},
		{name: "raw key", ref: validRef, header: "X-API-Key"},
		{name: "maximum lengths", ref: validRef, header: strings.Repeat("X", 128), prefix: strings.Repeat("A", 64)},
		{name: "header missing", ref: validRef, wantErr: true},
		{name: "header without ref", header: "X-API-Key", wantErr: true},
		{name: "prefix without ref", prefix: "Bearer ", wantErr: true},
		{name: "header too long", ref: validRef, header: strings.Repeat("X", 129), wantErr: true},
		{name: "prefix too long", ref: validRef, header: "X-API-Key", prefix: strings.Repeat("A", 65), wantErr: true},
		{name: "missing namespace", ref: "authentication/provider-key", header: "X-API-Key", wantErr: true},
		{name: "wrong resource type", ref: "consumerkey/team-a/provider-key", header: "X-API-Key", wantErr: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			messages := []proto.Message{
				&aidataplanev1.ModelTarget{
					BindingName:        "provider",
					Schema:             &aidataplanev1.APISchema{Name: aidataplanev1.APISchemaName_API_SCHEMA_NAME_OPENAI, Prefix: "/v1"},
					NetworkBackendName: "network", TargetName: "target",
					AuthenticationRef: tt.ref, AuthenticationHeader: tt.header, AuthenticationPrefix: tt.prefix,
					Weight: 1,
				},
				&aidataplanev1.MCPTargetEndpoint{
					NetworkBackendName: "network", BackendPath: "/mcp", TargetName: "target",
					AuthenticationRef: tt.ref, AuthenticationHeader: tt.header, AuthenticationPrefix: tt.prefix,
				},
			}
			for _, message := range messages {
				err := protovalidate.Validate(message)
				_, invalid := errors.AsType[*protovalidate.ValidationError](err)
				if (tt.wantErr && !invalid) || (!tt.wantErr && err != nil) {
					t.Errorf("Validate(%T) error = %v, want validation error presence %t", message, err, tt.wantErr)
				}
			}
		})
	}
}
