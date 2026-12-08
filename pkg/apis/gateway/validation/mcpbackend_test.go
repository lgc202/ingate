package validation

import (
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/validation/field"

	"github.com/lgc202/ingate/pkg/apis/gateway"
)

func TestValidateMCPBackend(t *testing.T) {
	for _, tt := range []struct {
		name      string
		mutate    func(*gateway.MCPBackend)
		wantField string
		wantType  field.ErrorType
	}{
		{name: "unresolved backend"},
		{
			name: "unresolved credential",
			mutate: func(backend *gateway.MCPBackend) {
				backend.Spec.SecurityPolicy = validUpstreamSecurityPolicy()
			},
		},
		{
			name: "missing namespace", mutate: func(backend *gateway.MCPBackend) { backend.Namespace = "" },
			wantField: "metadata.namespace", wantType: field.ErrorTypeRequired,
		},
		{
			name: "invalid namespace", mutate: func(backend *gateway.MCPBackend) { backend.Namespace = "Team.A" },
			wantField: "metadata.namespace", wantType: field.ErrorTypeInvalid,
		},
		{
			name: "missing backend", mutate: func(backend *gateway.MCPBackend) { backend.Spec.BackendRef.Name = "" },
			wantField: "spec.backendRef.name", wantType: field.ErrorTypeRequired,
		},
		{
			name: "invalid backend", mutate: func(backend *gateway.MCPBackend) { backend.Spec.BackendRef.Name = "team/backend" },
			wantField: "spec.backendRef.name", wantType: field.ErrorTypeInvalid,
		},
		{
			name: "invalid security policy",
			mutate: func(backend *gateway.MCPBackend) {
				backend.Spec.SecurityPolicy = validUpstreamSecurityPolicy()
				backend.Spec.SecurityPolicy.APIKey.Header = "MCP-Session-Id"
			},
			wantField: "spec.securityPolicy.apiKey.header", wantType: field.ErrorTypeForbidden,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			backend := validMCPBackend()
			if tt.mutate != nil {
				tt.mutate(backend)
			}

			errs := ValidateMCPBackend(backend)
			if tt.wantField == "" && len(errs) != 0 {
				t.Errorf("ValidateMCPBackend() = %v, want no errors", errs)
			}

			if tt.wantField != "" && (len(errs) != 1 || errs[0].Field != tt.wantField || errs[0].Type != tt.wantType) {
				t.Errorf("ValidateMCPBackend() = %v, want one %s error at %s", errs, tt.wantType, tt.wantField)
			}
		})
	}
}

func TestValidateMCPBackendUpdate(t *testing.T) {
	previous := validMCPBackend()
	previous.ResourceVersion = "1"
	next := previous.DeepCopy()
	next.Spec.SecurityPolicy = validUpstreamSecurityPolicy()

	if errs := ValidateMCPBackendUpdate(next, previous); len(errs) != 0 {
		t.Errorf("ValidateMCPBackendUpdate(added policy) = %v, want no errors", errs)
	}

	next.Name = "renamed"
	errs := ValidateMCPBackendUpdate(next, previous)
	if len(errs) != 1 || errs[0].Field != "metadata.name" || errs[0].Type != field.ErrorTypeInvalid {
		t.Errorf("ValidateMCPBackendUpdate(renamed) = %v, want one Invalid error at metadata.name", errs)
	}
}

func TestValidateMCPBackendStatusUpdate(t *testing.T) {
	previous := validMCPBackend()
	previous.ResourceVersion = "1"
	previous.Generation = 2
	next := previous.DeepCopy()
	next.Status.Conditions = []metav1.Condition{{
		Type:               "ResolvedRefs",
		Status:             metav1.ConditionFalse,
		Reason:             "SecretNotFound",
		Message:            "the referenced Secret does not exist",
		ObservedGeneration: previous.Generation,
		LastTransitionTime: metav1.Now(),
	}}

	if errs := ValidateMCPBackendStatusUpdate(next, previous); len(errs) != 0 {
		t.Errorf("ValidateMCPBackendStatusUpdate(valid conditions) = %v, want no errors", errs)
	}

	next.Status.Conditions[0].ObservedGeneration++
	errs := ValidateMCPBackendStatusUpdate(next, previous)
	if len(errs) != 1 || errs[0].Field != "status.conditions[0].observedGeneration" || errs[0].Type != field.ErrorTypeInvalid {
		t.Errorf("ValidateMCPBackendStatusUpdate(future observation) = %v, want one Invalid error at observedGeneration", errs)
	}
}

func validMCPBackend() *gateway.MCPBackend {
	return &gateway.MCPBackend{
		ObjectMeta: metav1.ObjectMeta{Namespace: "team-a", Name: "tools"},
		Spec: gateway.MCPBackendSpec{
			DisplayName: "工具服务",
			BackendRef:  gateway.BackendReference{Name: "missing-network"},
		},
	}
}
