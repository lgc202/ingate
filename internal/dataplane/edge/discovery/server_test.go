package discovery

import (
	"net/netip"
	"testing"
)

func TestCheckDialTargetIPBlocksSSRFAndRespectsPrivateAllowlist(t *testing.T) {
	t.Parallel()

	allow := []netip.Prefix{netip.MustParsePrefix("10.20.0.0/16")}

	// 永久禁止：回环与云元数据 169.254.169.254。
	for _, blocked := range []string{
		"127.0.0.1:8080",
		"[::1]:8080",
		"169.254.169.254:80",
		"0.0.0.0:80",
		"192.168.1.10:8080", // 不在白名单内的私网段。
	} {
		if err := checkDialTargetIP(blocked, allow); err == nil {
			t.Fatalf("checkDialTargetIP(%q) succeeded, want SSRF block", blocked)
		}
	}

	// 允许：公网 IP 与白名单私网段。
	for _, allowed := range []string{
		"8.8.8.8:443",
		"10.20.5.12:8080",
	} {
		if err := checkDialTargetIP(allowed, allow); err != nil {
			t.Fatalf("checkDialTargetIP(%q) error = %v, want allowed", allowed, err)
		}
	}
}
