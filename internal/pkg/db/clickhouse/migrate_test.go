package clickhouse

import (
	"strings"
	"testing"
)

func TestMigrateRejectsInvalidConfigBeforeOpeningConnection(t *testing.T) {
	err := Migrate(t.Context(), Config{Database: "ingate"})
	if err == nil || !strings.Contains(err.Error(), "addresses are required") {
		t.Errorf("Migrate(missing addresses) error = %v, want addresses required error", err)
	}
}
