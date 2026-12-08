package validation

import (
	"strings"
	"testing"

	"k8s.io/apimachinery/pkg/util/validation/field"
	"k8s.io/utils/ptr"

	"github.com/lgc202/ingate/pkg/apis/gateway"
)

func TestValidateUpstreamSecurityPolicy(t *testing.T) {
	for _, tt := range []struct {
		name      string
		policy    *gateway.UpstreamSecurityPolicy
		wantField string
		wantType  field.ErrorType
	}{
		{name: "omitted"},
		{name: "valid", policy: validUpstreamSecurityPolicy()},
		{name: "missing type", policy: &gateway.UpstreamSecurityPolicy{}, wantField: "type", wantType: field.ErrorTypeRequired},
		{name: "unknown type", policy: &gateway.UpstreamSecurityPolicy{Type: "OAuth2"}, wantField: "type", wantType: field.ErrorTypeNotSupported},
		{
			name: "missing apiKey", policy: &gateway.UpstreamSecurityPolicy{Type: gateway.UpstreamSecurityPolicyTypeAPIKey},
			wantField: "apiKey", wantType: field.ErrorTypeRequired,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			assertUpstreamPolicyError(t, tt.policy, tt.wantField, tt.wantType)
		})
	}
}

func TestValidateUpstreamAPIKeySecretName(t *testing.T) {
	for _, tt := range []struct {
		name     string
		secret   string
		wantType field.ErrorType
	}{
		{name: "empty", wantType: field.ErrorTypeRequired},
		{name: "DNS subdomain", secret: "provider.team-a"},
		{name: "maximum length", secret: strings.Repeat("a", 253)},
		{name: "too long", secret: strings.Repeat("a", 254), wantType: field.ErrorTypeInvalid},
		{name: "uppercase", secret: "Team", wantType: field.ErrorTypeInvalid},
		{name: "empty label", secret: "a..b", wantType: field.ErrorTypeInvalid},
		{name: "namespace separator", secret: "team/key", wantType: field.ErrorTypeInvalid},
		{name: "invalid label boundary", secret: "-team", wantType: field.ErrorTypeInvalid},
	} {
		t.Run(tt.name, func(t *testing.T) {
			policy := validUpstreamSecurityPolicy()
			policy.APIKey.SecretRef.Name = tt.secret

			assertUpstreamPolicyError(t, policy, "apiKey.secretRef.name", tt.wantType)
		})
	}
}

func TestValidateUpstreamAPIKeyHeader(t *testing.T) {
	for _, tt := range []struct {
		name     string
		header   string
		wantType field.ErrorType
	}{
		{name: "omitted"},
		{name: "authorization", header: "aUtHoRiZaTiOn"},
		{name: "custom", header: "X-API-Key"},
		{name: "token punctuation", header: "!#$%&'*+-.^_`|~"},
		{name: "maximum length", header: strings.Repeat("X", 128)},
		{name: "too long", header: strings.Repeat("X", 129), wantType: field.ErrorTypeInvalid},
		{name: "leading space", header: " X-Key", wantType: field.ErrorTypeInvalid},
		{name: "colon", header: "X:Key", wantType: field.ErrorTypeInvalid},
		{name: "control", header: "X-Key\r\n", wantType: field.ErrorTypeInvalid},
		{name: "unicode", header: "X-凭据", wantType: field.ErrorTypeInvalid},
		{name: "unreserved similar name", header: "X-Forwarded"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			policy := validUpstreamSecurityPolicy()
			policy.APIKey.Header = tt.header

			assertUpstreamPolicyError(t, policy, "apiKey.header", tt.wantType)
		})
	}

	for _, header := range []string{
		"Connection", "CONTENT-LENGTH", "Cookie", "Forwarded", "Host", "Keep-Alive", "ORIGIN",
		"Proxy-Authenticate", "Proxy-Authorization", "Proxy-Connection", "TE", "Trailer", "Transfer-Encoding", "Upgrade",
		"MCP-Session-Id", "X-AI-EG-Model", "X-Envoy-Internal", "X-Forwarded-For", "X-Ingate-Route",
	} {
		t.Run(header, func(t *testing.T) {
			policy := validUpstreamSecurityPolicy()
			policy.APIKey.Header = header

			assertUpstreamPolicyError(t, policy, "apiKey.header", field.ErrorTypeForbidden)
		})
	}
}

func TestValidateUpstreamAPIKeyPrefix(t *testing.T) {
	for _, tt := range []struct {
		name     string
		prefix   *string
		wantType field.ErrorType
	}{
		{name: "omitted"},
		{name: "explicit empty", prefix: ptr.To("")},
		{name: "ASCII bounds", prefix: ptr.To(" ~")},
		{name: "maximum length", prefix: ptr.To(strings.Repeat(" ", 64))},
		{name: "too long", prefix: ptr.To(strings.Repeat("a", 65)), wantType: field.ErrorTypeTooLong},
		{name: "CR", prefix: ptr.To("Token\r"), wantType: field.ErrorTypeInvalid},
		{name: "LF", prefix: ptr.To("Token\n"), wantType: field.ErrorTypeInvalid},
		{name: "NUL", prefix: ptr.To("Token\x00"), wantType: field.ErrorTypeInvalid},
		{name: "tab", prefix: ptr.To("Token\t"), wantType: field.ErrorTypeInvalid},
		{name: "DEL", prefix: ptr.To("Token\x7F"), wantType: field.ErrorTypeInvalid},
		{name: "non ASCII", prefix: ptr.To("密钥 "), wantType: field.ErrorTypeInvalid},
	} {
		t.Run(tt.name, func(t *testing.T) {
			policy := validUpstreamSecurityPolicy()
			policy.APIKey.Prefix = tt.prefix

			assertUpstreamPolicyError(t, policy, "apiKey.prefix", tt.wantType)
		})
	}
}

func TestResolveUpstreamAPIKeyHeader(t *testing.T) {
	for _, tt := range []struct {
		name, header           string
		prefix                 *string
		wantHeader, wantPrefix string
	}{
		{name: "default", wantHeader: "Authorization", wantPrefix: "Bearer "},
		{name: "case insensitive", header: "aUtHoRiZaTiOn", wantHeader: "Authorization", wantPrefix: "Bearer "},
		{name: "implicit header with explicit empty prefix", prefix: ptr.To(""), wantHeader: "Authorization"},
		{name: "explicit header with explicit empty prefix", header: "Authorization", prefix: ptr.To(""), wantHeader: "Authorization"},
		{name: "custom header", header: "X-API-Key", wantHeader: "X-API-Key"},
		{name: "custom prefix", header: "X-API-Key", prefix: ptr.To("Token "), wantHeader: "X-API-Key", wantPrefix: "Token "},
		{name: "custom authorization prefix", prefix: ptr.To(" Token  "), wantHeader: "Authorization", wantPrefix: " Token  "},
	} {
		t.Run(tt.name, func(t *testing.T) {
			gotHeader, gotPrefix := ResolveUpstreamAPIKeyHeader(tt.header, tt.prefix)
			if gotHeader != tt.wantHeader || gotPrefix != tt.wantPrefix {
				t.Errorf("ResolveUpstreamAPIKeyHeader() = (%q, %q), want (%q, %q)", gotHeader, gotPrefix, tt.wantHeader, tt.wantPrefix)
			}
		})
	}
}

func assertUpstreamPolicyError(t *testing.T, policy *gateway.UpstreamSecurityPolicy, member string, wantType field.ErrorType) {
	t.Helper()

	errs := ValidateUpstreamSecurityPolicy(policy, field.NewPath("spec", "securityPolicy"))
	if wantType == "" {
		if len(errs) != 0 {
			t.Errorf("ValidateUpstreamSecurityPolicy() = %v, want no errors", errs)
		}

		return
	}

	wantField := "spec.securityPolicy." + member
	if len(errs) != 1 || errs[0].Type != wantType || errs[0].Field != wantField {
		t.Errorf("ValidateUpstreamSecurityPolicy() = %v, want one %s error at %s", errs, wantType, wantField)
	}
}

func validUpstreamSecurityPolicy() *gateway.UpstreamSecurityPolicy {
	return &gateway.UpstreamSecurityPolicy{
		Type: gateway.UpstreamSecurityPolicyTypeAPIKey,
		APIKey: &gateway.UpstreamAPIKeyAuth{
			SecretRef: gateway.LocalSecretReference{Name: "provider-key"},
		},
	}
}
