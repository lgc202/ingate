package gateway

import "testing"

func TestNormalizeClusterAndInstanceGroup(t *testing.T) {
	if got := NormalizeCluster(""); got != DefaultCluster {
		t.Errorf("NormalizeCluster(\"\") = %q, want %q", got, DefaultCluster)
	}

	if got := NormalizeCluster("prod-east"); got != "prod-east" {
		t.Errorf("NormalizeCluster(\"prod-east\") = %q, want prod-east", got)
	}

	if got := NormalizeInstanceGroup(""); got != DefaultInstanceGroup {
		t.Errorf("NormalizeInstanceGroup(\"\") = %q, want %q", got, DefaultInstanceGroup)
	}

	if got := NormalizeInstanceGroup("canary"); got != "canary" {
		t.Errorf("NormalizeInstanceGroup(\"canary\") = %q, want canary", got)
	}
}

func TestEstimateCostMicrosWithCachedInput(t *testing.T) {
	got := EstimateCostMicros(2_500_000, 1_250_000, 10_000_000, 1000, 2000, 500)
	want := int64(2500 + 2500 + 5000)
	if got != want {
		t.Errorf("EstimateCostMicros() = %d, want %d", got, want)
	}

	if zero := EstimateCostMicros(2_500_000, 1_250_000, 10_000_000, 0, 0, 0); zero != 0 {
		t.Errorf("EstimateCostMicros(0 tokens) = %d, want 0", zero)
	}
}
