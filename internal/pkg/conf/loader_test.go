package conf

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type sampleConfig struct {
	Host string `json:"host"`
	Port int    `json:"port"`
}

func TestLoadYAMLFileDecodesValidConfig(t *testing.T) {
	path := writeConfig(t, "host: 127.0.0.1\nport: 8081\n")
	var got sampleConfig

	err := LoadYAMLFile(path, &got)
	if err != nil {
		t.Fatalf("LoadYAMLFile() error = %v, want nil", err)
	}

	if got.Host != "127.0.0.1" || got.Port != 8081 {
		t.Errorf("LoadYAMLFile() = %+v, want {Host:127.0.0.1 Port:8081}", got)
	}
}

func TestLoadYAMLFileAllowsEmptyFile(t *testing.T) {
	path := writeConfig(t, "  \n# only comments\n")
	var got sampleConfig

	if err := LoadYAMLFile(path, &got); err != nil {
		t.Fatalf("LoadYAMLFile(comment only) error = %v, want nil", err)
	}
}

func TestLoadYAMLFileRejectsInvalidInputs(t *testing.T) {
	tests := []struct {
		name   string
		input  string
		stage  string
		detail string
	}{
		{
			name:   "duplicate YAML key",
			input:  "port: 1\nport: 2\n",
			stage:  "decode YAML config",
			detail: "already defined",
		},
		{
			name:   "malformed YAML",
			input:  "host: 'unterminated",
			stage:  "decode YAML config",
			detail: "could not find end character",
		},
		{
			name:   "unknown field",
			input:  "unexpectedKey: true\n",
			stage:  "unmarshal config",
			detail: "unexpectedKey",
		},
		{
			name:   "wrong field type",
			input:  "port: not-an-int\n",
			stage:  "unmarshal config",
			detail: "cannot unmarshal string",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := writeConfig(t, tt.input)
			var dst sampleConfig

			err := LoadYAMLFile(path, &dst)
			if err == nil || !strings.Contains(err.Error(), path) || !strings.Contains(err.Error(), tt.stage) {
				t.Fatalf("LoadYAMLFile() error = %v, want stage %q and config path", err, tt.stage)
			}

			if cause := errors.Unwrap(err); cause == nil || !strings.Contains(cause.Error(), tt.detail) {
				t.Errorf("LoadYAMLFile() cause = %v, want detail %q", cause, tt.detail)
			}
		})
	}
}

func writeConfig(t *testing.T, input string) string {
	t.Helper()

	path := filepath.Join(t.TempDir(), "conf.yaml")
	if err := os.WriteFile(path, []byte(input), 0o600); err != nil {
		t.Fatal(err)
	}

	return path
}
