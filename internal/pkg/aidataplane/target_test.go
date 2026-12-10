package aidataplane

import (
	"slices"
	"testing"
)

func TestModelTargetName(t *testing.T) {
	config := loadFixture(t)
	backend, network := config.Backends[0], config.NetworkBackends[0]
	const want = "ai/target/89e156575b7ce006e67a7a224b1bead8bbd66687565a338b1ccf82e70f566f18"

	name, err := ModelTargetName(backend, network)

	if err != nil || name != want {
		t.Fatalf("ModelTargetName(golden) = (%q, %v), want (%q, nil)", name, err, want)
	}

	for _, tt := range []struct {
		name    string
		changed bool
		change  func(*Backend, *NetworkBackend)
	}{
		{name: "protocol binding", changed: true, change: func(b *Backend, _ *NetworkBackend) { b.Name += "-other" }},
		{name: "prefix", changed: true, change: func(b *Backend, _ *NetworkBackend) { b.Schema.Prefix = "/v2" }},
		{name: "model override", changed: true, change: func(b *Backend, _ *NetworkBackend) { b.ModelNameOverride = new("other") }},
		{name: "address", change: func(_ *Backend, n *NetworkBackend) { n.Endpoints[0].Address = "other.example.com" }},
		{name: "port", change: func(_ *Backend, n *NetworkBackend) { n.Endpoints[0].Port++ }},
		{name: "weight", change: func(_ *Backend, n *NetworkBackend) { n.Endpoints[0].Weight++ }},
	} {
		t.Run(tt.name, func(t *testing.T) {
			b, n := backend, network
			n.Endpoints = slices.Clone(network.Endpoints)
			tt.change(&b, &n)

			changed, err := ModelTargetName(b, n)

			if err != nil || (changed != name) != tt.changed {
				t.Errorf("ModelTargetName(changed %s) = (%q, %v), want changed=%t", tt.name, changed, err, tt.changed)
			}
		})
	}
}

func TestModelTargetNameOrderAndReferences(t *testing.T) {
	config := loadFixture(t)
	backend, network := config.Backends[0], config.NetworkBackends[0]
	network.Endpoints = append(network.Endpoints, Endpoint{Address: "192.0.2.1", Port: 8081, Weight: 2})
	before := slices.Clone(network.Endpoints)
	first, err := ModelTargetName(backend, network)
	if err != nil {
		t.Fatalf("ModelTargetName(first) error = %v", err)
	}

	if !slices.Equal(before, network.Endpoints) {
		t.Error("ModelTargetName(first) mutated source endpoint order")
	}

	slices.Reverse(network.Endpoints)

	second, err := ModelTargetName(backend, network)

	if err != nil || second != first {
		t.Errorf("ModelTargetName(reversed) = (%q, %v), want (%q, nil)", second, err, first)
	}

	network.Name = "team-b/model-network"

	name, err := ModelTargetName(backend, network)

	if err == nil || name != "" {
		t.Errorf("ModelTargetName(wrong network) = (%q, %v), want empty name and error", name, err)
	}
}

func TestMCPTargetName(t *testing.T) {
	config := loadFixture(t)
	network := config.NetworkBackends[1]
	const want = "ai/mcp-target/1602ef60fd2d69854ee71c19cf32d3c14f977260556424ca033acd6fd7d3cf6f"

	name, err := MCPTargetName(network)

	if err != nil || name != want {
		t.Fatalf("MCPTargetName(golden) = (%q, %v), want (%q, nil)", name, err, want)
	}

	for _, tt := range []struct {
		name    string
		changed bool
		change  func(*NetworkBackend)
	}{
		{name: "name", changed: true, change: func(n *NetworkBackend) { n.Name += "-other" }},
		{name: "address", change: func(n *NetworkBackend) { n.Endpoints[0].Address = "other.example.com" }},
		{name: "port", change: func(n *NetworkBackend) { n.Endpoints[0].Port++ }},
		{name: "weight", change: func(n *NetworkBackend) { n.Endpoints[0].Weight++ }},
	} {
		t.Run(tt.name, func(t *testing.T) {
			changedNetwork := network
			changedNetwork.Endpoints = slices.Clone(network.Endpoints)
			tt.change(&changedNetwork)

			changed, err := MCPTargetName(changedNetwork)

			if err != nil || (changed != name) != tt.changed {
				t.Errorf("MCPTargetName(changed %s) = (%q, %v), want changed=%t", tt.name, changed, err, tt.changed)
			}
		})
	}
}

func TestMCPTargetNameOrderAndEmptyName(t *testing.T) {
	config := loadFixture(t)
	network := config.NetworkBackends[1]
	network.Endpoints = append(network.Endpoints, Endpoint{Address: "192.0.2.1", Port: 8082, Weight: 2})
	before := slices.Clone(network.Endpoints)
	first, err := MCPTargetName(network)
	if err != nil {
		t.Fatalf("MCPTargetName(first) error = %v", err)
	}

	if !slices.Equal(before, network.Endpoints) {
		t.Error("MCPTargetName(first) mutated source endpoint order")
	}

	slices.Reverse(network.Endpoints)

	second, err := MCPTargetName(network)

	if err != nil || second != first {
		t.Errorf("MCPTargetName(reversed) = (%q, %v), want (%q, nil)", second, err, first)
	}

	network.Name = ""

	name, err := MCPTargetName(network)

	if err == nil || name != "" {
		t.Errorf("MCPTargetName(empty name) = (%q, %v), want empty name and error", name, err)
	}
}
