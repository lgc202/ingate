package postgres

import (
	"strings"
	"testing"
	"testing/fstest"
)

func TestMigrateFSRejectsInvalidDSNBeforeOpeningConnection(t *testing.T) {
	err := MigrateFS(t.Context(), "://invalid-dsn", fstest.MapFS{}, "goose_test_version")
	if err == nil || !strings.HasPrefix(err.Error(), "parse PostgreSQL DSN: ") {
		t.Errorf("MigrateFS(invalid DSN) error = %v, want parse PostgreSQL DSN error", err)
	}
}
