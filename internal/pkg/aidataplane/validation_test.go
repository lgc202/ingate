package aidataplane

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"k8s.io/utils/ptr"
)

func TestValidateInvalidConfig(t *testing.T) {
	tests := []struct {
		name   string
		change func(*Config)
	}{
		{
			name:   "scoped IPv6 backend",
			change: func(c *Config) { c.NetworkBackends[0].Endpoints[0].Address = "fe80::1%en0" },
		},
		{
			name: "equivalent IPv6 backend addresses",
			change: func(c *Config) {
				backend := &c.NetworkBackends[0]
				backend.Endpoints[0].Address = "2001:db8::1"
				alias := backend.Endpoints[0]
				alias.Address = "2001:0db8:0:0:0:0:0:1"
				backend.Endpoints = append(backend.Endpoints, alias)
			},
		},
		{
			name:   "IPv4 host",
			change: func(c *Config) { c.Listeners[0].Hosts[0].Hostname = new("192.0.2.1") },
		},
		{
			name: "format",
			change: func(c *Config) {
				c.FormatVersion = "v2"
			},
		},
		{
			name: "nil listeners",
			change: func(c *Config) {
				c.Listeners = nil
			},
		},
		{
			name: "nil backends",
			change: func(c *Config) {
				c.Backends = nil
			},
		},
		{
			name: "nil network",
			change: func(c *Config) {
				c.NetworkBackends = nil
			},
		},
		{
			name: "empty network name",
			change: func(c *Config) {
				c.NetworkBackends[0].Name = ""
				c.Backends[0].NetworkBackendName = ""
			},
		},
		{
			name: "duplicate network",
			change: func(c *Config) {
				c.NetworkBackends = append(c.NetworkBackends, c.NetworkBackends[0])
			},
		},
		{
			name: "no endpoints",
			change: func(c *Config) {
				c.NetworkBackends[0].Endpoints = []Endpoint{}
			},
		},
		{
			name: "address",
			change: func(c *Config) {
				c.NetworkBackends[0].Endpoints[0].Address = "https://model.example"
			},
		},
		{
			name: "endpoint port",
			change: func(c *Config) {
				c.NetworkBackends[0].Endpoints[0].Port = 65536
			},
		},
		{
			name: "weight",
			change: func(c *Config) {
				c.NetworkBackends[0].Endpoints[0].Weight = 0
			},
		},
		{
			name: "duplicate endpoint",
			change: func(c *Config) {
				backend := &c.NetworkBackends[0]
				backend.Endpoints = append(backend.Endpoints, backend.Endpoints[0])
			},
		},
		{
			name: "empty backend name",
			change: func(c *Config) {
				c.Backends[0].Name = ""
				c.Listeners[0].Hosts[0].ModelRoutes[0].Targets = []ModelRouteTarget{}
			},
		},
		{
			name: "duplicate backend",
			change: func(c *Config) {
				c.Backends = append(c.Backends, c.Backends[0])
			},
		},
		{
			name: "schema",
			change: func(c *Config) {
				c.Backends[0].Schema.Name = "Unknown"
			},
		},
		{
			name: "empty prefix",
			change: func(c *Config) {
				c.Backends[0].Schema.Prefix = ""
			},
		},
		{
			name: "nil override",
			change: func(c *Config) {
				c.Backends[0].ModelNameOverride = nil
			},
		},
		{
			name: "prefix authority",
			change: func(c *Config) {
				c.Backends[0].Schema.Prefix = "//model.example/v1"
			},
		},
		{
			name: "prefix escape",
			change: func(c *Config) {
				c.Backends[0].Schema.Prefix = "%zz"
			},
		},
		{
			name: "network reference",
			change: func(c *Config) {
				c.Backends[0].NetworkBackendName = "missing"
			},
		},
		{
			name: "listener port",
			change: func(c *Config) {
				c.Listeners[0].Port = 0
			},
		},
		{
			name: "duplicate port",
			change: func(c *Config) {
				c.Listeners = append(c.Listeners, c.Listeners[0])
			},
		},
		{
			name: "nil hosts",
			change: func(c *Config) {
				c.Listeners[0].Hosts = nil
			},
		},
		{
			name: "empty host name",
			change: func(c *Config) {
				c.Listeners[0].Hosts[0].Name = ""
			},
		},
		{
			name: "duplicate host",
			change: func(c *Config) {
				listener := &c.Listeners[0]
				listener.Hosts = append(listener.Hosts, listener.Hosts[0])
			},
		},
		{
			name: "wildcard host",
			change: func(c *Config) {
				c.Listeners[0].Hosts[0].Hostname = ptr.To("*.example.com")
			},
		},
		{
			name: "nil hostname",
			change: func(c *Config) {
				c.Listeners[0].Hosts[0].Hostname = nil
			},
		},
		{
			name: "nil models",
			change: func(c *Config) {
				c.Listeners[0].Hosts[0].ModelRoutes = nil
			},
		},
		{
			name: "model name",
			change: func(c *Config) {
				c.Listeners[0].Hosts[0].ModelRoutes[0].Name = ""
			},
		},
		{
			name: "duplicate model",
			change: func(c *Config) {
				host := &c.Listeners[0].Hosts[0]
				host.ModelRoutes = append(host.ModelRoutes, host.ModelRoutes[0])
			},
		},
		{
			name: "nil headers",
			change: func(c *Config) {
				c.Listeners[0].Hosts[0].ModelRoutes[0].Headers = nil
			},
		},
		{
			name: "two headers",
			change: func(c *Config) {
				route := &c.Listeners[0].Hosts[0].ModelRoutes[0]
				route.Headers = append(route.Headers, route.Headers[0])
			},
		},
		{
			name: "header name",
			change: func(c *Config) {
				c.Listeners[0].Hosts[0].ModelRoutes[0].Headers[0].Name = "x-other"
			},
		},
		{
			name: "header type",
			change: func(c *Config) {
				c.Listeners[0].Hosts[0].ModelRoutes[0].Headers[0].Type = "RegularExpression"
			},
		},
		{
			name: "empty model",
			change: func(c *Config) {
				c.Listeners[0].Hosts[0].ModelRoutes[0].Headers[0].Value = ""
			},
		},
		{
			name: "model reference",
			change: func(c *Config) {
				c.Listeners[0].Hosts[0].ModelRoutes[0].Targets[0].BackendName = "missing"
			},
		},
		{
			name: "nil model targets",
			change: func(c *Config) {
				c.Listeners[0].Hosts[0].ModelRoutes[0].Targets = nil
			},
		},
		{
			name: "model target weight out of range",
			change: func(c *Config) {
				c.Listeners[0].Hosts[0].ModelRoutes[0].Targets[0].Weight = 0
			},
		},
		{
			name: "model target priority out of range",
			change: func(c *Config) {
				c.Listeners[0].Hosts[0].ModelRoutes[0].Targets[0].Priority = 11
			},
		},
		{
			name: "nil mcp",
			change: func(c *Config) {
				c.Listeners[0].Hosts[0].MCPRoutes = nil
			},
		},
		{
			name: "mcp name",
			change: func(c *Config) {
				c.Listeners[0].Hosts[0].MCPRoutes[0].Name = ""
			},
		},
		{
			name: "duplicate mcp",
			change: func(c *Config) {
				host := &c.Listeners[0].Hosts[0]
				host.MCPRoutes = append(host.MCPRoutes, host.MCPRoutes[0])
			},
		},
		{
			name: "mcp relative path",
			change: func(c *Config) {
				c.Listeners[0].Hosts[0].MCPRoutes[0].Path = "mcp"
			},
		},
		{
			name: "mcp query",
			change: func(c *Config) {
				c.Listeners[0].Hosts[0].MCPRoutes[0].Path = "/mcp?token=x"
			},
		},
		{
			name: "mcp backend authority",
			change: func(c *Config) {
				c.Listeners[0].Hosts[0].MCPRoutes[0].Targets[0].BackendPath = "//other/stream"
			},
		},
		{
			name: "mcp long path",
			change: func(c *Config) {
				c.Listeners[0].Hosts[0].MCPRoutes[0].Targets[0].BackendPath = "/" + strings.Repeat("a", 1024)
			},
		},
		{
			name: "mcp reference",
			change: func(c *Config) {
				c.Listeners[0].Hosts[0].MCPRoutes[0].Targets[0].BackendName = "missing"
			},
		},
		{
			name: "nil mcp targets",
			change: func(c *Config) {
				c.Listeners[0].Hosts[0].MCPRoutes[0].Targets = nil
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := loadFixture(t)
			tt.change(&c)

			if err := Validate(c); err == nil {
				t.Errorf("Validate(%s) error = nil, want validation error", tt.name)
			}
		})
	}
}

func TestValidateUnavailableBackends(t *testing.T) {
	c := loadFixture(t)
	host := &c.Listeners[0].Hosts[0]
	host.Hostname = ptr.To("")
	host.ModelRoutes[0].Headers = []HeaderMatch{}
	host.ModelRoutes[0].Targets = []ModelRouteTarget{}
	host.MCPRoutes[0].Targets[0] = MCPRouteTarget{}
	c.Backends = []Backend{}
	c.NetworkBackends = []NetworkBackend{}

	if err := Validate(c); err != nil {
		t.Fatalf("Validate(unavailable targets and catch-all) error = %v, want nil", err)
	}
}

func TestValidateIPAddresses(t *testing.T) {
	for _, address := range []string{"192.0.2.1", "2001:db8::1"} {
		t.Run(address, func(t *testing.T) {
			c := loadFixture(t)
			c.NetworkBackends[0].Endpoints[0].Address = address

			if err := Validate(c); err != nil {
				t.Errorf("Validate(address %q) error = %v, want nil", address, err)
			}
		})
	}
}

func loadFixture(t *testing.T) Config {
	t.Helper()
	data, err := os.ReadFile("testdata/v1.json")
	if err != nil {
		t.Fatalf("ReadFile(testdata/v1.json) error = %v", err)
	}

	var config Config
	if err := json.Unmarshal(data, &config); err != nil {
		t.Fatalf("Unmarshal(testdata/v1.json) error = %v", err)
	}

	if err := Validate(config); err != nil {
		t.Fatalf("Validate(testdata/v1.json) error = %v", err)
	}

	return config
}
