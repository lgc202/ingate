// Package descriptor 定义 Controller 和 Policy 共享的 Envoy RLS 描述符契约。
package descriptor

const (
	Domain         = "ingate"
	Version        = "1"
	ScopeHTTPRoute = "http_route"

	KeyVersion   = "v"
	KeyScope     = "scope"
	KeyNamespace = "ns"
	KeyRoute     = "route"
	KeyRule      = "rule"
	KeyUnit      = "unit"
	KeyLimit     = "limit"
	EntryCount   = 7
)
