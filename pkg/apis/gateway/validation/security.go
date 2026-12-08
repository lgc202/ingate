package validation

import (
	"regexp"
	"strings"

	"k8s.io/apimachinery/pkg/util/validation/field"

	"github.com/lgc202/ingate/pkg/apis/gateway"
)

const upstreamAuthorizationHeader = "Authorization"

var upstreamAPIKeyHeaderPattern = regexp.MustCompile("^[!#$%&'*+\\-.^_`|~0-9A-Za-z]{1,128}$")

// ValidateUpstreamSecurityPolicy 校验上游认证配置。凭据是否可用由引用解析方判断。
func ValidateUpstreamSecurityPolicy(policy *gateway.UpstreamSecurityPolicy, path *field.Path) field.ErrorList {
	if policy == nil {
		return nil
	}

	var errs field.ErrorList
	switch policy.Type {
	case gateway.UpstreamSecurityPolicyTypeAPIKey:
		if policy.APIKey == nil {
			errs = append(errs, field.Required(path.Child("apiKey"), "APIKey authentication requires a Secret reference"))
		}
	case "":
		errs = append(errs, field.Required(path.Child("type"), "an authentication type is required"))
	default:
		errs = append(errs, field.NotSupported(path.Child("type"), policy.Type, []gateway.UpstreamSecurityPolicyType{
			gateway.UpstreamSecurityPolicyTypeAPIKey,
		}))
	}

	if policy.APIKey != nil {
		errs = append(errs, validateUpstreamAPIKeyAuth(policy.APIKey, path.Child("apiKey"))...)
	}

	return errs
}

// ResolveUpstreamAPIKeyHeader 返回已校验配置的实际请求头名和前缀，保留显式空前缀。
func ResolveUpstreamAPIKeyHeader(header string, prefix *string) (string, string) {
	if header == "" || strings.EqualFold(header, upstreamAuthorizationHeader) {
		header = upstreamAuthorizationHeader
	}

	if prefix != nil {
		return header, *prefix
	}

	if header == upstreamAuthorizationHeader {
		return header, "Bearer "
	}

	return header, ""
}

func validateUpstreamAPIKeyAuth(auth *gateway.UpstreamAPIKeyAuth, path *field.Path) field.ErrorList {
	errs := validateReferenceName(auth.SecretRef.Name, path.Child("secretRef", "name"))
	if auth.Header != "" {
		headerPath := path.Child("header")
		switch {
		case !upstreamAPIKeyHeaderPattern.MatchString(auth.Header):
			errs = append(errs, field.Invalid(headerPath, auth.Header, "must be an HTTP header token of at most 128 bytes"))
		case isReservedUpstreamAPIKeyHeader(auth.Header):
			errs = append(errs, field.Forbidden(headerPath, "must not be a reserved HTTP or gateway header"))
		}
	}

	if auth.Prefix != nil {
		errs = append(errs, validateUpstreamAPIKeyPrefix(*auth.Prefix, path.Child("prefix"))...)
	}

	return errs
}

func isReservedUpstreamAPIKeyHeader(header string) bool {
	header = strings.ToLower(header)
	switch header {
	case "connection", "content-length", "cookie", "forwarded", "host", "keep-alive", "origin",
		"proxy-authenticate", "proxy-authorization", "proxy-connection", "te", "trailer", "transfer-encoding", "upgrade":
		return true
	}

	for _, prefix := range [...]string{"mcp-", "x-ai-eg-", "x-envoy-", "x-forwarded-", "x-ingate-"} {
		if strings.HasPrefix(header, prefix) {
			return true
		}
	}

	return false
}

func validateUpstreamAPIKeyPrefix(prefix string, path *field.Path) field.ErrorList {
	const maxPrefixBytes = 64
	if len(prefix) > maxPrefixBytes {
		return field.ErrorList{field.TooLong(path, prefix, maxPrefixBytes)}
	}

	for i := range len(prefix) {
		if prefix[i] < 0x20 || prefix[i] > 0x7e {
			return field.ErrorList{field.Invalid(path, prefix, "must contain only printable ASCII characters")}
		}
	}

	return nil
}
