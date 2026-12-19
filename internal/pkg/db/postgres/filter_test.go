package postgres

import (
	"testing"

	"github.com/google/go-cmp/cmp"
)

func TestPageBoundsClampsInvalidInputs(t *testing.T) {
	tests := []struct {
		page, pageSize int
		wantLimit      int
		wantOffset     int
	}{
		{page: 0, pageSize: 20, wantLimit: 20, wantOffset: 0},
		{page: -5, pageSize: 20, wantLimit: 20, wantOffset: 0},
		{page: 1, pageSize: 0, wantLimit: 20, wantOffset: 0},
		{page: 1, pageSize: 500, wantLimit: 200, wantOffset: 0},
		{page: 3, pageSize: 20, wantLimit: 20, wantOffset: 40},
	}

	for _, tt := range tests {
		limit, offset := PageBounds(tt.page, tt.pageSize)
		if limit != tt.wantLimit || offset != tt.wantOffset {
			t.Errorf("PageBounds(%d, %d) = (%d, %d), want (%d, %d)", tt.page, tt.pageSize, limit, offset, tt.wantLimit, tt.wantOffset)
		}
	}
}

func TestLikePatternEscapesWildcards(t *testing.T) {
	if got := LikePattern(""); got != nil {
		t.Fatalf("LikePattern(empty) = %q, want nil", *got)
	}

	got := LikePattern("订单%_!")
	if got == nil || *got != "%订单!%!_!!%" {
		t.Errorf("LikePattern(wildcards) = %v, want %%订单!%%!_!!%%", got)
	}
}

func TestJSONBFilters(t *testing.T) {
	gateway, err := GatewayRefFilter("edge")
	if err != nil || string(gateway) != `[{"gateway":"edge"}]` {
		t.Errorf("GatewayRefFilter(edge) = (%q, %v), want [{\"gateway\":\"edge\"}]", gateway, err)
	}

	if empty, err := GatewayRefFilter(""); err != nil || empty != nil {
		t.Errorf("GatewayRefFilter(empty) = (%q, %v), want nil", empty, err)
	}

	ruleBackend, err := RuleTargetBackendFilter("orders-svc")
	if err != nil || string(ruleBackend) != `[{"targets":[{"backend":"orders-svc"}]}]` {
		t.Errorf("RuleTargetBackendFilter(orders-svc) = (%q, %v)", ruleBackend, err)
	}

	if empty, err := RuleTargetBackendFilter(""); err != nil || empty != nil {
		t.Errorf("RuleTargetBackendFilter(empty) = (%q, %v), want nil", empty, err)
	}

	targetBackend, err := TargetBackendFilter("mcp-search")
	if err != nil || string(targetBackend) != `[{"backend":"mcp-search"}]` {
		t.Errorf("TargetBackendFilter(mcp-search) = (%q, %v)", targetBackend, err)
	}

	if empty, err := TargetBackendFilter(""); err != nil || empty != nil {
		t.Errorf("TargetBackendFilter(empty) = (%q, %v), want nil", empty, err)
	}

	quoted, err := GatewayRefFilter(`a"b\c`)
	if err != nil {
		t.Fatalf("GatewayRefFilter(quoted) error = %v", err)
	}

	if diff := cmp.Diff(`[{"gateway":"a\"b\\c"}]`, string(quoted)); diff != "" {
		t.Errorf("GatewayRefFilter(quoted) mismatch (-want +got):\n%s", diff)
	}
}
