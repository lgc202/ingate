package resource

import (
	"net/url"
	"strings"

	"github.com/lgc202/ingate/internal/pkg/gateway"
)

// SetDefaultsBackend 应用普通 HTTP Backend 的缺省端点权重与自动推导 SNI。
func SetDefaultsBackend(backend *Backend) {
	if backend == nil {
		return
	}

	SetDefaultsUpstreamNetwork(&backend.UpstreamNetwork)
}

// SetDefaultsAIBackend 应用模型上游的默认路径、端点权重、SNI 与按协议区分的默认认证头。
func SetDefaultsAIBackend(backend *AIBackend) {
	if backend == nil {
		return
	}

	SetDefaultsUpstreamNetwork(&backend.UpstreamNetwork)
	backend.BasePath = NormalizeAIBasePath(backend.Provider, backend.BasePath)

	defaultHeader := "Authorization"
	if backend.Provider == gateway.AIProviderAnthropic {
		defaultHeader = "x-api-key"
	}

	setDefaultsUpstreamAuth(backend.Auth, defaultHeader)
}

// NormalizeAIBasePath 补全默认上游 API 路径并规范化相对前缀。
func NormalizeAIBasePath(provider gateway.AIProvider, basePath string) string {
	if (provider == gateway.AIProviderOpenAI || provider == gateway.AIProviderAnthropic) && basePath == "" {
		return "/v1"
	}

	if basePath != "" && !strings.HasPrefix(basePath, "/") {
		if parsed, err := url.Parse(basePath); err == nil && !parsed.IsAbs() {
			return "/" + basePath
		}
	}

	return basePath
}

// SetDefaultsMCPBackend 为省略的上游路径设置 /mcp，并补齐端点权重、SNI 与认证头默认值。
func SetDefaultsMCPBackend(backend *MCPBackend) {
	if backend == nil {
		return
	}

	SetDefaultsUpstreamNetwork(&backend.UpstreamNetwork)
	if backend.Path == "" {
		backend.Path = "/mcp"
	}

	setDefaultsUpstreamAuth(backend.Auth, "Authorization")
}

// SetDefaultsUpstreamNetwork 为省略权重的端点补齐默认权重 1，并在单域名 TLS 时自动推导 SNI。
func SetDefaultsUpstreamNetwork(net *UpstreamNetwork) {
	if net == nil {
		return
	}

	for i := range net.Endpoints {
		if net.Endpoints[i].Weight == 0 {
			net.Endpoints[i].Weight = 1
		}
	}

	if net.TLS != nil && net.TLS.SNI == "" {
		if derived := deriveSingleDNSHost(net.Endpoints); derived != "" {
			net.TLS.SNI = derived
		}
	}
}

// SetDefaultsHTTPRoute 应用缺省匹配路径、目标权重和已配置限流的缺省故障策略。
func SetDefaultsHTTPRoute(route *HTTPRoute) {
	if route == nil {
		return
	}

	setDefaultsRateLimit(route.RateLimit)

	for i := range route.Rules {
		rule := &route.Rules[i]
		for j := range rule.Targets {
			if rule.Targets[j].Weight == 0 {
				rule.Targets[j].Weight = 1
			}
		}

		if len(rule.Matches) == 0 {
			rule.Matches = []HTTPRouteMatch{{}}
		}

		for j := range rule.Matches {
			match := &rule.Matches[j]
			if match.Path == nil {
				match.Path = &PathMatch{}
			}

			if match.Path.Type == "" {
				match.Path.Type = PathMatchPrefix
			}

			if match.Path.Value == "" {
				match.Path.Value = "/"
			}
		}
	}
}

// SetDefaultsModelRoute 应用缺省目标权重、鉴权模式和限流故障策略。
func SetDefaultsModelRoute(route *ModelRoute) {
	if route == nil {
		return
	}

	setDefaultsRateLimit(route.RateLimit)
	if auth := route.Authentication; auth != nil && auth.Mode == "" && len(auth.Grants) == 0 {
		auth.Mode = ClientAuthModeNone
	}

	for i := range route.Rules {
		rule := &route.Rules[i]
		for j := range rule.Targets {
			if rule.Targets[j].Weight == 0 {
				rule.Targets[j].Weight = 1
			}
		}
	}
}

// SetDefaultsMCPRoute 为省略的入口路径设置 /mcp，并补齐鉴权与限流缺省策略。
func SetDefaultsMCPRoute(route *MCPRoute) {
	if route == nil {
		return
	}

	setDefaultsRateLimit(route.RateLimit)
	if route.Path == "" {
		route.Path = "/mcp"
	}

	if auth := route.Authentication; auth != nil && auth.Mode == "" && len(auth.Grants) == 0 {
		auth.Mode = ClientAuthModeNone
	}
}

// SetDefaultsConsumer 应用调用方已配置限流的缺省故障策略。
func SetDefaultsConsumer(consumer *Consumer) {
	if consumer == nil {
		return
	}

	setDefaultsRateLimit(consumer.RateLimit)
}

func setDefaultsRateLimit(config *RateLimitConfig) {
	if config != nil && config.FailureMode == "" {
		config.FailureMode = FailureModeFailOpen
	}
}

func setDefaultsUpstreamAuth(auth *UpstreamAuth, defaultHeader string) {
	if auth == nil {
		return
	}

	if auth.Type == "" {
		auth.Type = UpstreamAuthTypeAPIKey
	}

	if auth.Type != UpstreamAuthTypeAPIKey {
		return
	}

	if auth.Header == "" {
		auth.Header = defaultHeader
	}

	if auth.Prefix == nil {
		prefix := ""
		if strings.EqualFold(auth.Header, "Authorization") {
			prefix = "Bearer "
		}

		auth.Prefix = &prefix
	}
}
