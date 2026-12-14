package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lgc202/ingate/internal/pkg/version"
)

func TestCommandReportsVersionWithoutLoadingConfig(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing.yaml")
	for _, flag := range []string{"--version", "-v"} {
		t.Run(flag, func(t *testing.T) {
			cmd := newCommand()
			cmd.SetArgs([]string{"--conf", missing, flag})
			var output bytes.Buffer
			cmd.SetOut(&output)

			err := cmd.ExecuteContext(t.Context())

			if err != nil || output.String() != version.Get().Text()+"\n" {
				t.Errorf("%s output = %q, error = %v, want build version and nil", flag, output.String(), err)
			}
		})
	}
}

func TestCommandValidatesArgumentsAndLoadsSelectedConfig(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing.yaml")
	tests := []struct {
		args []string
		want string
	}{
		{args: []string{"unexpected"}, want: "unknown command"},
		{args: []string{"migrate", "unexpected"}, want: "unknown command"},
		{args: []string{"--unknown"}, want: "unknown flag"},
		{args: []string{"--conf", missing}, want: missing},
	}
	for _, tt := range tests {
		t.Run(strings.Join(tt.args, " "), func(t *testing.T) {
			cmd := newCommand()
			if flag := cmd.PersistentFlags().Lookup("conf"); flag == nil || flag.DefValue != "configs/sink-worker.yaml" {
				t.Fatalf("--conf default = %v, want configs/sink-worker.yaml", flag)
			}

			var output bytes.Buffer
			cmd.SetOut(&output)
			cmd.SetErr(&output)
			cmd.SetArgs(tt.args)

			err := cmd.ExecuteContext(t.Context())

			if err == nil || !strings.Contains(err.Error(), tt.want) || output.Len() != 0 {
				t.Errorf("ExecuteContext(%v) error = %v, output = %q, want %q and silent output", tt.args, err, output.String(), tt.want)
			}
		})
	}
}

func TestCommandMigrateUsesConfiguration(t *testing.T) {
	path := filepath.Join(t.TempDir(), "migration.yaml")
	if err := os.WriteFile(path, []byte("clickhouse:\n  database: ingate\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	for _, args := range [][]string{
		{"migrate", "--conf", path},
		{"--conf", path, "migrate"},
	} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			cmd := newCommand()
			var output bytes.Buffer
			cmd.SetOut(&output)
			cmd.SetErr(&output)
			cmd.SetArgs(args)

			err := cmd.ExecuteContext(t.Context())
			if output.Len() != 0 || err == nil || !strings.Contains(err.Error(), "migrate ClickHouse database") {
				t.Errorf("ExecuteContext(%v) error = %v, output = %q, want ClickHouse migration failure", args, err, output.String())
			}
		})
	}
}

func TestCommandHelpListsMigrate(t *testing.T) {
	cmd := newCommand()
	var output bytes.Buffer
	cmd.SetOut(&output)
	cmd.SetArgs([]string{"--help"})

	if err := cmd.ExecuteContext(t.Context()); err != nil || !strings.Contains(output.String(), "migrate") {
		t.Errorf("ExecuteContext(--help) output = %q, error = %v, want help listing migrate", output.String(), err)
	}
}
