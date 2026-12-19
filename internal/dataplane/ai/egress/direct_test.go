package egress

import (
	"errors"
	"net/http"
	"net/netip"
	"testing"
	"time"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func TestManagedPoolDisabledByDefaultAndAllowlistOnly(t *testing.T) {
	disabled := NewManagedPool(DirectPoolConfig{})
	if _, ok := disabled.ClientForHost("api.openai.com"); ok {
		t.Error("disabled pool must not return direct client")
	}

	enabled := NewManagedPool(DirectPoolConfig{Enabled: true})
	defer enabled.CloseIdleConnections()

	if _, ok := enabled.ClientForHost("api.openai.com:443"); !ok {
		t.Error("enabled pool should return client for api.openai.com")
	}

	if _, ok := enabled.ClientForHost("api.anthropic.com"); !ok {
		t.Error("enabled pool should return client for api.anthropic.com")
	}

	if _, ok := enabled.ClientForHost("internal.vllm.local"); ok {
		t.Error("enabled pool must reject non-allowlisted custom upstream")
	}
}

func TestDirectPoolSSRFGuardBlocksNonPublicIPs(t *testing.T) {
	blocked := []string{
		"127.0.0.1",
		"::1",
		"169.254.169.254",
		"10.0.0.5",
		"172.16.1.2",
		"192.168.1.10",
		"100.64.0.1",
		"fc00::1",
		"0.0.0.0",
	}

	for _, ip := range blocked {
		addr := netip.MustParseAddr(ip)
		if !isBlockedDirectAddr(addr) {
			t.Errorf("isBlockedDirectAddr(%s) = false, want true", ip)
		}
	}

	allowed := []string{"1.1.1.1", "8.8.8.8", "2606:4700:4700::1111"}
	for _, ip := range allowed {
		addr := netip.MustParseAddr(ip)
		if isBlockedDirectAddr(addr) {
			t.Errorf("isBlockedDirectAddr(%s) = true, want false", ip)
		}
	}
}

func TestDirectPoolCircuitBreakerOpensAndRecovers(t *testing.T) {
	now := time.Date(2026, 12, 19, 0, 0, 0, 0, time.UTC)
	breaker := &providerBreaker{
		failureThreshold: 2,
		cooldown:         30 * time.Second,
		now:              func() time.Time { return now },
	}

	calls := 0
	rt := &circuitRoundTripper{
		breaker: breaker,
		base: roundTripFunc(func(_ *http.Request) (*http.Response, error) {
			calls++
			if calls <= 2 {
				return &http.Response{StatusCode: http.StatusBadGateway}, nil
			}

			return &http.Response{StatusCode: http.StatusOK}, nil
		}),
	}

	req, _ := http.NewRequest(http.MethodPost, "https://api.openai.com/v1/chat/completions", nil)
	_, _ = rt.RoundTrip(req)
	_, _ = rt.RoundTrip(req)

	if _, err := rt.RoundTrip(req); !errors.Is(err, ErrCircuitOpen) {
		t.Fatalf("third RoundTrip error = %v, want ErrCircuitOpen", err)
	}

	now = now.Add(31 * time.Second)
	resp, err := rt.RoundTrip(req)
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("after cooldown RoundTrip = (%+v, %v), want 200 nil", resp, err)
	}
}
