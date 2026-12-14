package clickhouse

import (
	"strings"
	"testing"

	pkgconf "github.com/lgc202/ingate/internal/pkg/conf"
)

func TestMigrateRejectsInvalidConfigBeforeOpeningConnection(t *testing.T) {
	err := Migrate(t.Context(), &pkgconf.ClickHouse{Database: "ingate"})
	if err == nil || !strings.Contains(err.Error(), "addresses are required") {
		t.Errorf("Migrate(missing addresses) error = %v, want addresses required error", err)
	}
}
