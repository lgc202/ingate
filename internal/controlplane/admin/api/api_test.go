package api

import (
	"testing"

	"github.com/lgc202/ingate/internal/controlplane/resource"
)

func TestCreateCredentialRequestValidate(t *testing.T) {
	validAPIKey := &CreateCredentialRequest{
		Type:   resource.CredentialTypeAPIKey,
		APIKey: "sk-ant-api03-valid",
	}
	if err := validAPIKey.Validate(); err != nil {
		t.Fatalf("Validate(valid api_key) = %v, want nil", err)
	}

	mixed := &CreateCredentialRequest{
		Type:           resource.CredentialTypeAPIKey,
		APIKey:         "sk-valid",
		CertificatePEM: "cert",
	}
	if err := mixed.Validate(); err == nil {
		t.Error("Validate(mixed fields) = nil, want error")
	}

	invalidTLS := &CreateCredentialRequest{
		Type:           resource.CredentialTypeTLS,
		CertificatePEM: "cert-only",
	}
	if err := invalidTLS.Validate(); err == nil {
		t.Error("Validate(tls missing privateKeyPem) = nil, want error")
	}

	validCA := &CreateCredentialRequest{
		Type:        resource.CredentialTypeCABundle,
		CABundlePEM: "-----BEGIN CERTIFICATE-----\n...",
	}
	if err := validCA.Validate(); err != nil {
		t.Fatalf("Validate(valid ca_bundle) = %v, want nil", err)
	}
}

func TestUpstreamAuthInputValidate(t *testing.T) {
	if err := (&UpstreamAuthInput{Credential: "openai-key"}).Validate(); err != nil {
		t.Fatalf("Validate(credential ref) = %v, want nil", err)
	}

	if err := (&UpstreamAuthInput{InlineAPIKey: "sk-inline-key"}).Validate(); err != nil {
		t.Fatalf("Validate(inline apiKey) = %v, want nil", err)
	}

	if err := (&UpstreamAuthInput{Credential: "a", InlineAPIKey: "b"}).Validate(); err == nil {
		t.Error("Validate(both credential and inlineApiKey) = nil, want error")
	}

	if err := (&UpstreamAuthInput{}).Validate(); err == nil {
		t.Error("Validate(neither credential nor inlineApiKey) = nil, want error")
	}
}

func TestListAccessLogsRequestValidate(t *testing.T) {
	if err := (&ListAccessLogsRequest{ModelOnly: true}).Validate(); err != nil {
		t.Fatalf("Validate(modelOnly) = %v, want nil", err)
	}

	if err := (&ListAccessLogsRequest{ModelOnly: true, MCPOnly: true}).Validate(); err == nil {
		t.Error("Validate(modelOnly && mcpOnly) = nil, want error")
	}
}
