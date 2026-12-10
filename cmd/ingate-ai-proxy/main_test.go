package main

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"
)

func TestCommandHelpAndVersionWithoutConfig(t *testing.T) {
	for _, option := range []string{"--help", "--version", "-v"} {
		t.Run(option, func(t *testing.T) {
			var stdout bytes.Buffer
			configFile := filepath.Join(t.TempDir(), "missing.yaml")

			err := execute(t, []string{option, "--conf", configFile}, &stdout)

			if err != nil || stdout.Len() == 0 {
				t.Errorf("execute(%s) stdout/error = %q/%v, want success without reading config", option, stdout.String(), err)
			}
		})
	}
}

func TestCommandRejectsUnknownFlagAndMissingConfig(t *testing.T) {
	for _, tt := range []struct {
		name string
		args []string
		want string
	}{
		{name: "unknown flag", args: []string{"--unknown"}, want: "unknown flag"},
		{name: "positional argument", args: []string{"unused"}, want: "unknown command"},
		{name: "missing config", args: []string{"--conf", filepath.Join(t.TempDir(), "missing.yaml")}, want: "load AI Proxy config"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var stdout bytes.Buffer

			err := execute(t, tt.args, &stdout)

			if stdout.Len() != 0 || err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("execute(%s) stdout/error = %q/%v, want %q with diagnostic", tt.name, stdout.String(), err, tt.want)
			}
		})
	}
}

func execute(t *testing.T, args []string, stdout *bytes.Buffer) error {
	t.Helper()

	cmd := newCommand()
	cmd.SetArgs(args)
	cmd.SetOut(stdout)

	return cmd.ExecuteContext(t.Context())
}
