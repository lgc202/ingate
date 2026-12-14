package postgres

import (
	"strings"
	"testing"
)

func TestMigrateRejectsInvalidDSNBeforeOpeningConnection(t *testing.T) {
	err := Migrate(t.Context(), "://invalid-dsn")
	if err == nil || !strings.HasPrefix(err.Error(), "parse PostgreSQL DSN: ") {
		t.Errorf("Migrate(invalid DSN) error = %v, want parse PostgreSQL DSN error", err)
	}
}
