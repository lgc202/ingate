package opsstore

import (
	"io/fs"
	"testing"
)

func TestEmbeddedMigrationsPresent(t *testing.T) {
	t.Parallel()

	entries, err := fs.ReadDir(embeddedMigrations, "migrations")
	if err != nil {
		t.Fatalf("ReadDir(migrations) error = %v", err)
	}

	if len(entries) == 0 {
		t.Fatal("expected at least one embedded opsstore migration")
	}
}
