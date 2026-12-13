package main

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lgc202/ingate/internal/pkg/version"
)

type failingWriter struct{}

func TestCommandVersionSkipsConfiguration(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing.yaml")
	for _, args := range [][]string{
		{"--version"},
		{"-v"},
		{"--version", "--conf", missing},
	} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			var stdout bytes.Buffer

			err := execute(t, args, &stdout)
			if err != nil {
				t.Fatal(err)
			}

			if got, want := stdout.String(), version.Get().Text()+"\n"; got != want {
				t.Errorf("execute(%v) stdout = %q, want %q", args, got, want)
			}
		})
	}
}

func TestCommandVersionFalseStillLoadsConfiguration(t *testing.T) {
	args := []string{"--version=false", "--conf", filepath.Join(t.TempDir(), "missing.yaml")}
	var stdout bytes.Buffer

	err := execute(t, args, &stdout)

	if stdout.Len() != 0 || err == nil || !strings.Contains(err.Error(), "load Admin API config") {
		t.Errorf("execute(%v) stdout/error = %q/%v, want empty stdout and config error", args, stdout.String(), err)
	}
}

func TestCommandRejectsInvalidArguments(t *testing.T) {
	tests := []struct {
		args     []string
		wantText string
	}{
		{args: []string{"--unknown"}, wantText: "unknown flag"},
		{args: []string{"--version=invalid"}, wantText: "invalid argument"},
		{args: []string{"unused"}, wantText: "unknown command"},
		{args: []string{"migrate", "unused"}, wantText: "unknown command"},
	}

	for _, tt := range tests {
		t.Run(strings.Join(tt.args, " "), func(t *testing.T) {
			var stdout bytes.Buffer

			err := execute(t, tt.args, &stdout)

			if stdout.Len() != 0 || err == nil || !strings.Contains(err.Error(), tt.wantText) {
				t.Errorf("execute(%v) stdout/error = %q/%v, want empty stdout and %q", tt.args, stdout.String(), err, tt.wantText)
			}
		})
	}
}

func TestCommandMigrateUsesConfiguration(t *testing.T) {
	example, err := os.ReadFile("../../configs/admin-api.yaml")
	if err != nil {
		t.Fatal(err)
	}

	path := filepath.Join(t.TempDir(), "migration.yaml")
	malformedDSN := strings.Replace(string(example), "postgres://ingate:change-me@127.0.0.1:5432/ingate?sslmode=disable", "://malformed-dsn", 1)
	if malformedDSN == string(example) {
		t.Fatal("could not replace the example DSN with an invalid value")
	}

	if err := os.WriteFile(path, []byte(malformedDSN), 0o600); err != nil {
		t.Fatal(err)
	}

	for _, args := range [][]string{
		{"migrate", "--conf", path},
		{"--conf", path, "migrate"},
	} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			var stdout bytes.Buffer

			err := execute(t, args, &stdout)

			if stdout.Len() != 0 || err == nil || !strings.Contains(err.Error(), "migrate Admin API database") {
				t.Errorf("execute(%v) stdout/error = %q/%v, want migration DSN failure", args, stdout.String(), err)
			}
		})
	}
}

func TestCommandHelp(t *testing.T) {
	var stdout bytes.Buffer

	err := execute(t, []string{"--help"}, &stdout)

	if err != nil || !strings.Contains(stdout.String(), "migrate") {
		t.Errorf("execute(--help) stdout/error = %q/%v, want help with migration command", stdout.String(), err)
	}
}

func TestCommandVersionOutputFailure(t *testing.T) {
	err := execute(t, []string{"--version"}, failingWriter{})
	if !errors.Is(err, io.ErrClosedPipe) {
		t.Errorf("execute(--version, failing output) error = %v, want closed pipe", err)
	}
}

func execute(t *testing.T, args []string, stdout io.Writer) error {
	t.Helper()

	cmd := newCommand()
	cmd.SetArgs(args)
	cmd.SetOut(stdout)

	return cmd.ExecuteContext(t.Context())
}

func (failingWriter) Write([]byte) (int, error) {
	return 0, io.ErrClosedPipe
}
