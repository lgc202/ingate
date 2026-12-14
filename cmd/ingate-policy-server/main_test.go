package main

import (
	"bytes"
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
		{args: []string{"--unknown"}, want: "unknown flag"},
		{args: []string{"--conf", missing}, want: missing},
	}
	for _, tt := range tests {
		t.Run(tt.args[0], func(t *testing.T) {
			cmd := newCommand()
			if flag := cmd.Flags().Lookup("conf"); flag == nil || flag.DefValue != "configs/policy-server.yaml" {
				t.Fatalf("--conf default = %v, want configs/policy-server.yaml", flag)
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
