package apiclient

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestNewAndLoadConfig(t *testing.T) {
	kubeconfig := writeTestKubeconfig(t)

	cfg, err := LoadConfig("", kubeconfig, "ingate-test")
	if err != nil {
		t.Fatalf("LoadConfig() error = %v, want nil", err)
	}

	if !strings.Contains(cfg.UserAgent, "ingate-test") {
		t.Errorf("LoadConfig().UserAgent = %q, want suffix containing %q", cfg.UserAgent, "ingate-test")
	}

	clients, err := New(kubeconfig, "ingate-test")
	if err != nil {
		t.Fatalf("New() error = %v, want nil", err)
	}

	if clients.Gateway == nil || clients.Core == nil || clients.Metadata == nil {
		t.Fatalf("New() returned nil client field: %+v", clients)
	}
}

func TestLoadConfigErrors(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing.kubeconfig")
	if _, err := LoadConfig("", missing, ""); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("LoadConfig(missing) error = %v, want os.ErrNotExist", err)
	}

	invalid := filepath.Join(t.TempDir(), "invalid.kubeconfig")
	if err := os.WriteFile(invalid, []byte("not: [valid: kubeconfig"), 0o600); err != nil {
		t.Fatalf("write invalid kubeconfig: %v", err)
	}

	if _, err := LoadConfig("", invalid, ""); err == nil {
		t.Error("LoadConfig(invalid) error = nil, want error")
	}
}

func writeTestKubeconfig(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "kubeconfig.yaml")
	data := `apiVersion: v1
kind: Config
clusters:
  - name: test
    cluster:
      server: https://127.0.0.1:1
contexts:
  - name: test
    context:
      cluster: test
current-context: test
`
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatalf("write test kubeconfig: %v", err)
	}

	return path
}
