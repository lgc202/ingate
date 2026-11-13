package validation

import (
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/validation/field"

	"github.com/lgc202/ingate/pkg/apis/gateway"
)

func TestValidateBackendSecurityPolicy(t *testing.T) {
	for _, tt := range []struct {
		name      string
		mutate    func(*gateway.BackendSecurityPolicy)
		wantField string
		wantType  field.ErrorType
	}{
		{name: "unresolved references", mutate: func(*gateway.BackendSecurityPolicy) {}},
		{
			name: "multiple targets",
			mutate: func(p *gateway.BackendSecurityPolicy) {
				p.Spec.TargetRefs = append(p.Spec.TargetRefs, gateway.LocalPolicyTargetReference{
					Group: gateway.GroupName, Kind: "AIBackend", Name: "another-model",
				})
			},
		},
		{
			name: "missing namespace", mutate: func(p *gateway.BackendSecurityPolicy) { p.Namespace = "" },
			wantField: "metadata.namespace", wantType: field.ErrorTypeRequired,
		},
		{
			name: "empty targets", mutate: func(p *gateway.BackendSecurityPolicy) { p.Spec.TargetRefs = nil },
			wantField: "spec.targetRefs", wantType: field.ErrorTypeRequired,
		},
		{
			name: "unsupported group", mutate: func(p *gateway.BackendSecurityPolicy) { p.Spec.TargetRefs[0].Group = "other.io" },
			wantField: "spec.targetRefs[0].group", wantType: field.ErrorTypeNotSupported,
		},
		{
			name: "unsupported kind", mutate: func(p *gateway.BackendSecurityPolicy) { p.Spec.TargetRefs[0].Kind = "Backend" },
			wantField: "spec.targetRefs[0].kind", wantType: field.ErrorTypeNotSupported,
		},
		{
			name: "invalid target name", mutate: func(p *gateway.BackendSecurityPolicy) { p.Spec.TargetRefs[0].Name = "Invalid" },
			wantField: "spec.targetRefs[0].name", wantType: field.ErrorTypeInvalid,
		},
		{
			name: "duplicate targets",
			mutate: func(p *gateway.BackendSecurityPolicy) {
				p.Spec.TargetRefs = append(p.Spec.TargetRefs, p.Spec.TargetRefs[0])
			},
			wantField: "spec.targetRefs[1]", wantType: field.ErrorTypeDuplicate,
		},
		{
			name: "missing type", mutate: func(p *gateway.BackendSecurityPolicy) { p.Spec.Type = "" },
			wantField: "spec.type", wantType: field.ErrorTypeRequired,
		},
		{
			name: "unsupported type", mutate: func(p *gateway.BackendSecurityPolicy) { p.Spec.Type = "Passthrough" },
			wantField: "spec.type", wantType: field.ErrorTypeNotSupported,
		},
		{
			name: "missing API key configuration", mutate: func(p *gateway.BackendSecurityPolicy) { p.Spec.APIKey = nil },
			wantField: "spec.apiKey", wantType: field.ErrorTypeRequired,
		},
		{
			name: "missing Secret", mutate: func(p *gateway.BackendSecurityPolicy) { p.Spec.APIKey.SecretRef.Name = "" },
			wantField: "spec.apiKey.secretRef.name", wantType: field.ErrorTypeRequired,
		},
		{
			name: "invalid Secret", mutate: func(p *gateway.BackendSecurityPolicy) { p.Spec.APIKey.SecretRef.Name = "Invalid" },
			wantField: "spec.apiKey.secretRef.name", wantType: field.ErrorTypeInvalid,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			policy := validBackendSecurityPolicy()
			tt.mutate(policy)

			errs := ValidateBackendSecurityPolicy(policy)

			if tt.wantField == "" {
				if len(errs) != 0 {
					t.Errorf("ValidateBackendSecurityPolicy() = %v, want no errors", errs)
				}

				return
			}

			if len(errs) != 1 || errs[0].Field != tt.wantField || errs[0].Type != tt.wantType {
				t.Errorf("ValidateBackendSecurityPolicy() = %v, want one %s at %s", errs, tt.wantType, tt.wantField)
			}
		})
	}
}

func validBackendSecurityPolicy() *gateway.BackendSecurityPolicy {
	return &gateway.BackendSecurityPolicy{
		ObjectMeta: metav1.ObjectMeta{Namespace: "team-a", Name: "provider-auth"},
		Spec: gateway.BackendSecurityPolicySpec{
			TargetRefs: []gateway.LocalPolicyTargetReference{{Group: gateway.GroupName, Kind: "AIBackend", Name: "provider"}},
			Type:       gateway.BackendSecurityPolicyTypeAPIKey,
			APIKey:     &gateway.BackendSecurityPolicyAPIKey{SecretRef: gateway.LocalSecretReference{Name: "provider-key"}},
		},
	}
}
