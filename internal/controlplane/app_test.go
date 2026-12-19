package controlplane

import (
	"testing"

	"github.com/lgc202/ingate/internal/controlplane/store/configstore"
)

func TestParseRoles(t *testing.T) {
	t.Parallel()

	mask, err := ParseRoles("all")
	if err != nil {
		t.Fatalf("ParseRoles(all) error = %v", err)
	}

	if !mask.Has(RoleAPI) || !mask.Has(RoleXDS) || mask.Has(RoleAnalyzer) {
		t.Fatalf("ParseRoles(all) = %b, want api|xds", mask)
	}

	mask, err = ParseRoles("xds,analyzer")
	if err != nil {
		t.Fatalf("ParseRoles(xds,analyzer) error = %v", err)
	}

	if mask.Has(RoleAPI) || !mask.Has(RoleXDS) || !mask.Has(RoleAnalyzer) {
		t.Fatalf("ParseRoles(xds,analyzer) = %b, want xds|analyzer", mask)
	}

	if _, err := ParseRoles("bogus"); err == nil {
		t.Fatal("ParseRoles(bogus) succeeded, want error")
	}
}

func TestWatermarkTagRoundTrip(t *testing.T) {
	t.Parallel()

	want := configstore.Watermark{Initialized: true, Count: 12, XorRevision: 98765, MaxRevision: 44}
	tag := formatWatermarkTag(want)
	got := parseWatermarkTag(tag)
	if got != want {
		t.Fatalf("parseWatermarkTag(%q) = %+v, want %+v", tag, got, want)
	}

	if empty := parseWatermarkTag(""); empty.Initialized {
		t.Fatalf("empty tag should produce uninitialized watermark")
	}
}
