package postgres

import (
	"testing"

	"github.com/google/go-cmp/cmp"
)

func TestPageBoundsClampsNonPositivePageNumber(t *testing.T) {
	tests := []struct {
		size, number int32
		wantLimit    int64
		wantOffset   int64
	}{
		{size: 20, number: 0, wantLimit: 20, wantOffset: 0},
		{size: 20, number: -5, wantLimit: 20, wantOffset: 0},
		{size: 20, number: 1, wantLimit: 20, wantOffset: 0},
		{size: 20, number: 3, wantLimit: 20, wantOffset: 40},
	}

	for _, tt := range tests {
		limit, offset := PageBounds(tt.size, tt.number)
		if limit != tt.wantLimit || offset != tt.wantOffset {
			t.Errorf("PageBounds(%d, %d) = (%d, %d), want (%d, %d)", tt.size, tt.number, limit, offset, tt.wantLimit, tt.wantOffset)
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
	gateway, err := GatewayFilter("edge")
	if err != nil || string(gateway) != `[{"name":"edge"}]` {
		t.Errorf("GatewayFilter(edge) = (%q, %v), want [{\"name\":\"edge\"}]", gateway, err)
	}

	if empty, err := GatewayFilter(""); err != nil || empty != nil {
		t.Errorf("GatewayFilter(empty) = (%q, %v), want nil", empty, err)
	}

	ruleBackend, err := RuleBackendFilter("orders-svc")
	if err != nil || string(ruleBackend) != `[{"backendRefs":[{"name":"orders-svc"}]}]` {
		t.Errorf("RuleBackendFilter(orders-svc) = (%q, %v)", ruleBackend, err)
	}

	if empty, err := RuleBackendFilter(""); err != nil || empty != nil {
		t.Errorf("RuleBackendFilter(empty) = (%q, %v), want nil", empty, err)
	}

	backendRef, err := BackendRefFilter("mcp-search")
	if err != nil || string(backendRef) != `[{"name":"mcp-search"}]` {
		t.Errorf("BackendRefFilter(mcp-search) = (%q, %v)", backendRef, err)
	}

	if empty, err := BackendRefFilter(""); err != nil || empty != nil {
		t.Errorf("BackendRefFilter(empty) = (%q, %v), want nil", empty, err)
	}

	// 验证特殊字符由 JSON 编码安全转义，而不是字符串拼接。
	quoted, err := GatewayFilter(`a"b\c`)
	if err != nil {
		t.Fatalf("GatewayFilter(quoted) error = %v", err)
	}

	if diff := cmp.Diff(`[{"name":"a\"b\\c"}]`, string(quoted)); diff != "" {
		t.Errorf("GatewayFilter(quoted) mismatch (-want +got):\n%s", diff)
	}
}
