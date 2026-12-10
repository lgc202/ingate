package aidataplane

import (
	"regexp"
	"strings"
)

var (
	mcpToolNamePattern          = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,128}$`)
	upstreamAPIKeyHeaderPattern = regexp.MustCompile("^[!#$%&'*+\\-.^_`|~0-9A-Za-z]{1,128}$")
)

// ValidMCPToolName reports whether a tool name fits the gateway's MCP tool naming contract.
func ValidMCPToolName(name string) bool {
	return mcpToolNamePattern.MatchString(name)
}

// ValidUpstreamAPIKeyHeader reports whether a header name is a bounded HTTP token.
func ValidUpstreamAPIKeyHeader(header string) bool {
	return upstreamAPIKeyHeaderPattern.MatchString(header)
}

// ReservedUpstreamAPIKeyHeader identifies headers reserved by HTTP or the gateway.
func ReservedUpstreamAPIKeyHeader(header string) bool {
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

// ValidUpstreamAPIKeyPrefix reports whether a prefix fits in 64 printable ASCII bytes.
func ValidUpstreamAPIKeyPrefix(prefix string) bool {
	if len(prefix) > 64 {
		return false
	}

	for i := range len(prefix) {
		if prefix[i] < 0x20 || prefix[i] > 0x7e {
			return false
		}
	}

	return true
}
