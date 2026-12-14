package v1alpha1

import (
	"net/url"
	"strings"

	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/utils/ptr"
)

// SetDefaultsAIBackend 应用上游路径前缀与按协议区分的默认认证头，不推断 API 格式或网络目标。
func SetDefaultsAIBackend(backend *AIBackend) {
	backend.Spec.Schema = NormalizeAISchema(backend.Spec.Schema)
	defaultHeader := "Authorization"
	if backend.Spec.Schema.Name == APISchemaAnthropic {
		defaultHeader = "x-api-key"
	}

	setDefaultsUpstreamSecurityPolicy(backend.Spec.SecurityPolicy, defaultHeader)
}

// NormalizeAISchema 补全默认路径并规范化旧版本 API 已接受的相对前缀。
func NormalizeAISchema(schema APISchema) APISchema {
	if (schema.Name == APISchemaOpenAI || schema.Name == APISchemaAnthropic) && schema.Prefix == "" {
		schema.Prefix = "/v1"
	}

	if schema.Prefix != "" && !strings.HasPrefix(schema.Prefix, "/") {
		if parsed, err := url.Parse(schema.Prefix); err == nil && !parsed.IsAbs() {
			schema.Prefix = "/" + schema.Prefix
		}
	}

	return schema
}

// SetDefaultsHTTPRoute 应用缺省匹配路径和已配置限流的缺省故障策略。
func SetDefaultsHTTPRoute(route *HTTPRoute) {
	setDefaultsRateLimit(route.Spec.RateLimit)

	for i := range route.Spec.Rules {
		rule := &route.Spec.Rules[i]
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

// SetDefaultsModelRoute 应用已声明 Header 条件的缺省匹配方式、鉴权模式和限流故障策略，保留空匹配及规则顺序。
func SetDefaultsModelRoute(route *ModelRoute) {
	setDefaultsRateLimit(route.Spec.RateLimit)
	if auth := route.Spec.Authentication; auth != nil && auth.Mode == "" && len(auth.Grants) == 0 {
		auth.Mode = ClientAuthModeNone
	}

	for i := range route.Spec.Rules {
		rule := &route.Spec.Rules[i]
		for j := range rule.BackendRefs {
			ref := &rule.BackendRefs[j]
			if ref.Weight == nil {
				ref.Weight = ptr.To(int32(1))
			}
		}

		for j := range rule.Matches {
			match := &rule.Matches[j]
			for k := range match.Headers {
				header := &match.Headers[k]
				if header.Type == "" {
					header.Type = HeaderMatchExact
				}
			}
		}
	}
}

// SetDefaultsMCPBackend 为省略的上游路径设置 /mcp，保留显式值。
func SetDefaultsMCPBackend(backend *MCPBackend) {
	if backend.Spec.Path == nil {
		backend.Spec.Path = ptr.To("/mcp")
	}

	setDefaultsUpstreamSecurityPolicy(backend.Spec.SecurityPolicy, "Authorization")
}

// SetDefaultsMCPRoute 为省略的入口路径设置 /mcp，并补齐鉴权与限流缺省策略。
func SetDefaultsMCPRoute(route *MCPRoute) {
	setDefaultsRateLimit(route.Spec.RateLimit)
	if route.Spec.Path == nil {
		route.Spec.Path = ptr.To("/mcp")
	}

	if auth := route.Spec.Authentication; auth != nil && auth.Mode == "" && len(auth.Grants) == 0 {
		auth.Mode = ClientAuthModeNone
	}
}

// SetDefaultsConsumer 应用调用方已配置限流的缺省故障策略。
func SetDefaultsConsumer(consumer *Consumer) {
	setDefaultsRateLimit(consumer.Spec.RateLimit)
}

func setDefaultsRateLimit(config *RateLimitConfig) {
	if config != nil && config.FailureMode == "" {
		config.FailureMode = RateLimitFailureModeFailOpen
	}
}

func setDefaultsUpstreamSecurityPolicy(policy *UpstreamSecurityPolicy, defaultHeader string) {
	if policy == nil || policy.Type != UpstreamSecurityPolicyTypeAPIKey || policy.APIKey == nil {
		return
	}

	auth := policy.APIKey
	if auth.Header == "" {
		auth.Header = defaultHeader
	}

	if auth.Prefix == nil {
		prefix := ""
		if strings.EqualFold(auth.Header, "Authorization") {
			prefix = "Bearer "
		}

		auth.Prefix = ptr.To(prefix)
	}
}

func addDefaultingFuncs(scheme *runtime.Scheme) error {
	scheme.AddTypeDefaultingFunc(&MCPBackend{}, func(obj any) {
		SetDefaultsMCPBackend(obj.(*MCPBackend))
	})
	scheme.AddTypeDefaultingFunc(&MCPBackendList{}, func(obj any) {
		list := obj.(*MCPBackendList)
		for i := range list.Items {
			SetDefaultsMCPBackend(&list.Items[i])
		}
	})
	scheme.AddTypeDefaultingFunc(&MCPRoute{}, func(obj any) {
		SetDefaultsMCPRoute(obj.(*MCPRoute))
	})
	scheme.AddTypeDefaultingFunc(&MCPRouteList{}, func(obj any) {
		list := obj.(*MCPRouteList)
		for i := range list.Items {
			SetDefaultsMCPRoute(&list.Items[i])
		}
	})
	scheme.AddTypeDefaultingFunc(&ModelRoute{}, func(obj any) {
		SetDefaultsModelRoute(obj.(*ModelRoute))
	})
	scheme.AddTypeDefaultingFunc(&ModelRouteList{}, func(obj any) {
		list := obj.(*ModelRouteList)
		for i := range list.Items {
			SetDefaultsModelRoute(&list.Items[i])
		}
	})
	scheme.AddTypeDefaultingFunc(&AIBackend{}, func(obj any) {
		SetDefaultsAIBackend(obj.(*AIBackend))
	})
	scheme.AddTypeDefaultingFunc(&AIBackendList{}, func(obj any) {
		list := obj.(*AIBackendList)
		for i := range list.Items {
			SetDefaultsAIBackend(&list.Items[i])
		}
	})
	scheme.AddTypeDefaultingFunc(&HTTPRoute{}, func(obj any) {
		SetDefaultsHTTPRoute(obj.(*HTTPRoute))
	})
	scheme.AddTypeDefaultingFunc(&HTTPRouteList{}, func(obj any) {
		list := obj.(*HTTPRouteList)
		for i := range list.Items {
			SetDefaultsHTTPRoute(&list.Items[i])
		}
	})
	scheme.AddTypeDefaultingFunc(&Consumer{}, func(obj any) {
		SetDefaultsConsumer(obj.(*Consumer))
	})
	scheme.AddTypeDefaultingFunc(&ConsumerList{}, func(obj any) {
		list := obj.(*ConsumerList)
		for i := range list.Items {
			SetDefaultsConsumer(&list.Items[i])
		}
	})

	return nil
}
