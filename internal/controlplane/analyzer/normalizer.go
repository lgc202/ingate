package analyzer

import (
	"encoding/json"
	"net/http"
	"strings"

	"github.com/lgc202/ingate/internal/controlplane/resource"
	"github.com/lgc202/ingate/internal/pkg/gateway"
)

var loginPathKeywords = []string{
	"login",
	"signin",
	"sign-in",
	"sign_in",
	"authenticate",
	"auth/token",
	"oauth/token",
	"oauth2/token",
	"sessions",
	"session",
}

// NormalizePath 将高基数动态路径片段归一化为低基数模板路径（如 /users/42 -> /users/{id}）。
func NormalizePath(rawPath string) string {
	path := rawPath
	if idx := strings.IndexAny(path, "?#"); idx >= 0 {
		path = path[:idx]
	}

	path = strings.TrimSpace(path)
	if path == "" {
		return "/"
	}

	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}

	parts := strings.Split(path, "/")
	for i := 1; i < len(parts); i++ {
		seg := parts[i]
		if seg == "" {
			continue
		}

		parts[i] = normalizeSegment(seg)
	}

	return strings.Join(parts, "/")
}

// DetectSuspectedLogin 判断归一化后的接口是否疑似业务登录接口，并生成建议的账号识别规则草案。
func DetectSuspectedLogin(host, method, pathTemplate string) (bool, string) {
	if !strings.EqualFold(method, http.MethodPost) && !strings.EqualFold(method, http.MethodPut) {
		return false, ""
	}

	lower := strings.ToLower(pathTemplate)
	matched := false
	for _, kw := range loginPathKeywords {
		if strings.HasSuffix(lower, "/"+kw) || strings.Contains(lower, "/"+kw+"/") {
			matched = true
			break
		}
	}

	if !matched {
		return false, ""
	}

	suggestion := resource.AccountRule{
		DisplayName:       "Auto-suggested login rule for " + host,
		Host:              host,
		LoginPath:         pathTemplate,
		PrincipalSource:   gateway.PrincipalSourceSessionCookie,
		ExtractorKey:      "session_id",
		LoginAccountField: "username",
		SessionCookieName: "session_id",
		SessionTTLSeconds: 1800,
		FailureMode:       resource.FailureModeFailOpen,
		Enabled:           false,
	}

	raw, err := json.Marshal(suggestion)
	if err != nil {
		return true, ""
	}

	return true, string(raw)
}

func normalizeSegment(seg string) string {
	switch {
	case isUUID(seg):
		return "{uuid}"
	case isDigits(seg):
		return "{id}"
	case isEmail(seg):
		return "{email}"
	case isOpaqueToken(seg):
		return "{token}"
	default:
		return seg
	}
}

func isUUID(s string) bool {
	if len(s) != 36 {
		return false
	}

	for i := 0; i < len(s); i++ {
		if i == 8 || i == 13 || i == 18 || i == 23 {
			if s[i] != '-' {
				return false
			}

			continue
		}

		if !isHexChar(s[i]) {
			return false
		}
	}

	return true
}

func isDigits(s string) bool {
	if len(s) == 0 {
		return false
	}

	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}

	return true
}

func isEmail(s string) bool {
	at := strings.IndexByte(s, '@')
	if at <= 0 || at >= len(s)-3 {
		return false
	}

	return strings.ContainsRune(s[at+1:], '.')
}

func isOpaqueToken(s string) bool {
	if len(s) < 16 {
		return false
	}

	hasDigit := false
	hasAlpha := false
	allHex := true

	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= '0' && c <= '9':
			hasDigit = true
		case (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z'):
			hasAlpha = true
			if !isHexChar(c) {
				allHex = false
			}
		case c == '-' || c == '_':
			allHex = false
		default:
			return false
		}
	}

	return allHex || (hasDigit && hasAlpha)
}

func isHexChar(c byte) bool {
	return (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')
}
