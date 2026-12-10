package aidataplane

import "testing"

func TestTLSTargetsAndValidation(t *testing.T) {
	config := loadFixture(t)
	backend, network := config.Backends[0], config.NetworkBackends[0]
	previousModel, err := ModelTargetName(backend, network)
	if err != nil {
		t.Fatalf("ModelTargetName(plaintext) error = %v, want nil", err)
	}

	previousMCP, err := MCPTargetName(network)
	if err != nil {
		t.Fatalf("MCPTargetName(plaintext) error = %v, want nil", err)
	}

	for _, identity := range []string{"service.example.com", "other.example.com"} {
		network.TLS = &BackendTLSSettings{SNI: identity, WellKnownCACertificates: "System"}
		config.NetworkBackends[0] = network

		if err := Validate(config); err != nil {
			t.Fatalf("Validate(TLS=%q) error = %v, want nil", identity, err)
		}

		model, err := ModelTargetName(backend, network)
		if err != nil || model != previousModel {
			t.Errorf("ModelTargetName(TLS=%q) = (%q, %v), want unchanged target", identity, model, err)
		}

		mcp, err := MCPTargetName(network)
		if err != nil || mcp != previousMCP {
			t.Errorf("MCPTargetName(TLS=%q) = (%q, %v), want unchanged target", identity, mcp, err)
		}

		previousModel, previousMCP = model, mcp
	}

	for _, tls := range []BackendTLSSettings{
		{},
		{SNI: "192.0.2.1", WellKnownCACertificates: "System"},
		{SNI: "service.example.com", WellKnownCACertificates: "Private"},
	} {
		config.NetworkBackends[0].TLS = &tls

		if err := Validate(config); err == nil {
			t.Errorf("Validate(TLS=%+v) error = nil, want validation error", tls)
		}
	}
}
