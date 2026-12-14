package policyserver

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadConfigRequiresValidServerAndRedis(t *testing.T) {
	const valid = `server:
  socket: /run/ingate/policy.sock
  max_concurrent_rls: 256
  shutdown_timeout: 2s
redis:
  addrs: ["127.0.0.1:6379"]
  ping_timeout: 1s
`
	tests := []struct {
		name string
		yaml string
	}{
		{"missing server", valid[strings.Index(valid, "redis:"):]},
		{"missing redis", valid[:strings.Index(valid, "redis:")]},
		{"relative socket", strings.Replace(valid, "/run/ingate/", "", 1)},
		{"missing concurrency", strings.Replace(valid, "  max_concurrent_rls: 256\n", "", 1)},
		{"zero concurrency", strings.Replace(valid, "256", "0", 1)},
		{"missing shutdown timeout", strings.Replace(valid, "  shutdown_timeout: 2s\n", "", 1)},
		{"zero shutdown timeout", strings.Replace(valid, "2s", "0s", 1)},
		{"duplicate fields", valid + "  ping_timeout: 5s\n"},
		{"unknown field", valid + "  unknown: true\n"},
	}
	path := filepath.Join(t.TempDir(), "policy.yaml")
	if err := os.WriteFile(path, []byte(valid), 0o600); err != nil {
		t.Fatal(err)
	}

	config, err := loadConfig(path)
	if err != nil || config.GetServer().GetMaxConcurrentRls() != 256 {
		t.Fatalf("loadConfig() = %v, %v, want valid config without a log section", config, err)
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := os.WriteFile(path, []byte(tt.yaml), 0o600); err != nil {
				t.Fatal(err)
			}

			if _, err := loadConfig(path); err == nil {
				t.Error("loadConfig() error = nil, want validation error")
			}
		})
	}
}

func TestExampleConfigs(t *testing.T) {
	for _, path := range []string{"../../configs/policy-server.yaml", "../../deploy/dev/policy-server.yaml"} {
		t.Run(path, func(t *testing.T) {
			config, err := loadConfig(path)
			if err != nil {
				t.Fatalf("loadConfig(%s) error = %v, want nil", path, err)
			}

			if config.GetServer().GetSocket() != "/run/ingate/policy.sock" {
				t.Errorf("loadConfig(%s) socket = %q, want /run/ingate/policy.sock", path, config.GetServer().GetSocket())
			}
		})
	}
}
