package resource

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/lgc202/ingate/internal/pkg/gateway"
)

func TestValidateCredentialAndJSONExcludesPayload(t *testing.T) {
	cred := Credential{
		Meta:        ResourceMeta{Namespace: "default", Name: "openai-key"},
		DisplayName: "OpenAI Prod",
		Type:        CredentialTypeAPIKey,
		KeyPrefix:   "sk-proj",
		Payload:     &CredentialPayload{APIKey: "sk-proj-secret:token+1/2=3"},
	}
	if err := ValidateCredential(&cred); err != nil {
		t.Fatalf("ValidateCredential(valid api_key) = %v, want nil", err)
	}

	raw, err := json.Marshal(cred)
	if err != nil {
		t.Fatalf("json.Marshal(cred) = %v", err)
	}

	if strings.Contains(string(raw), "sk-proj-secret") {
		t.Errorf("marshaled Credential leaked plaintext payload: %s", raw)
	}

	invalid := cred
	invalid.Payload = &CredentialPayload{APIKey: "bad key with space"}
	if err := ValidateCredential(&invalid); err == nil {
		t.Error("ValidateCredential(api_key with space) = nil, want error")
	}

	tlsCred := Credential{
		Meta:    ResourceMeta{Namespace: "default", Name: "edge-cert"},
		Type:    CredentialTypeTLS,
		Payload: &CredentialPayload{CertificatePEM: "-----BEGIN CERTIFICATE-----"},
	}
	if err := ValidateCredential(&tlsCred); err == nil {
		t.Error("ValidateCredential(tls missing privateKeyPem) = nil, want error")
	}
}

func TestSelfContainedAIBackendDefaultsAndValidation(t *testing.T) {
	ai := AIBackend{
		Meta:     ResourceMeta{Namespace: "default", Name: "claude"},
		Provider: gateway.AIProviderAnthropic,
		UpstreamNetwork: UpstreamNetwork{
			Endpoints: []Endpoint{{Address: "api.anthropic.com", Port: 443}},
			TLS:       &UpstreamTLS{},
		},
		Auth: &UpstreamAuth{Credential: "anthropic-key"},
	}
	SetDefaultsAIBackend(&ai)

	if err := ValidateAIBackend(&ai); err != nil {
		t.Fatalf("ValidateAIBackend(valid) = %v, want nil", err)
	}

	if ai.BasePath != "/v1" || ai.Endpoints[0].Weight != 1 || ai.TLS.SNI != "api.anthropic.com" {
		t.Errorf("defaults = (basePath=%q, weight=%d, sni=%q), want (/v1, 1, api.anthropic.com)", ai.BasePath, ai.Endpoints[0].Weight, ai.TLS.SNI)
	}

	if ai.Auth.Header != "x-api-key" || ai.Auth.Prefix == nil || *ai.Auth.Prefix != "" {
		t.Errorf("anthropic auth defaults = (header=%q, prefix=%v), want (x-api-key, \"\")", ai.Auth.Header, ai.Auth.Prefix)
	}

	ipNoSNI := Backend{
		Meta: ResourceMeta{Namespace: "default", Name: "ip-tls"},
		UpstreamNetwork: UpstreamNetwork{
			Endpoints: []Endpoint{{Address: "10.0.0.1", Port: 443, Weight: 1}},
			TLS:       &UpstreamTLS{},
		},
	}
	if err := ValidateBackend(&ipNoSNI); err == nil {
		t.Error("ValidateBackend(IP TLS without SNI or insecureSkipVerify) = nil, want error")
	}
}

func TestValidateGatewayAndRouteWasmScoping(t *testing.T) {
	gw := Gateway{
		Meta: ResourceMeta{Namespace: "default", Name: "edge"},
		Listeners: []Listener{
			{Name: "https", Protocol: ProtocolHTTPS, Port: 443, Hostname: "api.example.com", TLS: &ListenerTLS{Credential: "edge-cert"}},
		},
		Plugins: []PluginBinding{{Name: "waf", Runtime: PluginRuntimeWasm, Enabled: true}},
	}
	if err := ValidateGateway(&gw); err != nil {
		t.Fatalf("ValidateGateway(valid wasm) = %v, want nil", err)
	}

	httpRoute := HTTPRoute{
		Meta:        ResourceMeta{Namespace: "default", Name: "orders"},
		GatewayRefs: []GatewayRef{{Gateway: "edge"}},
		Rules: []HTTPRouteRule{{
			Targets: []HTTPTarget{{Backend: "orders-a", Weight: 80}, {Backend: "orders-b", Weight: 20}},
		}},
		Plugins: []PluginBinding{{Name: "waf", Runtime: PluginRuntimeWasm, Enabled: true}},
	}
	if err := ValidateHTTPRoute(&httpRoute); err == nil || !strings.Contains(err.Error(), "gateway level") {
		t.Errorf("ValidateHTTPRoute(wasm plugin) = %v, want gateway level error", err)
	}
}

func TestValidateModelRouteRulesAndConstraints(t *testing.T) {
	valid := ModelRoute{
		Meta:        ResourceMeta{Namespace: "default", Name: "chat"},
		GatewayRefs: []GatewayRef{{Gateway: "edge"}},
		Rules: []ModelRouteRule{
			{
				Models:  []string{"gpt-4o", "gpt-4o-mini"},
				Targets: []ModelTarget{{Backend: "openai-prod"}},
			},
			{
				Models:  []string{"*"},
				Targets: []ModelTarget{{Backend: "openai-fallback", Priority: 1}},
			},
		},
	}
	SetDefaultsModelRoute(&valid)
	if err := ValidateModelRoute(&valid); err != nil {
		t.Fatalf("ValidateModelRoute(valid) = %v, want nil", err)
	}

	mixed := valid
	mixed.Rules = []ModelRouteRule{{
		Models:  []string{"*", "gpt-4o"},
		Targets: []ModelTarget{{Backend: "openai-prod", Weight: 1}},
	}}
	if err := ValidateModelRoute(&mixed); err == nil {
		t.Error("ValidateModelRoute(mixed wildcard) = nil, want error")
	}

	tooManyTargets := valid
	targets := make([]ModelTarget, 9)
	for i := range targets {
		targets[i] = ModelTarget{Backend: "openai-prod", Weight: 1}
	}

	tooManyTargets.Rules = []ModelRouteRule{{Targets: targets}}
	if err := ValidateModelRoute(&tooManyTargets); err == nil {
		t.Error("ValidateModelRoute(9 targets) = nil, want error")
	}
}
