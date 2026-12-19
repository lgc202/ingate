package resource

import (
	"errors"
	"fmt"
	"strings"
)

const maxModelRouteTargets = 8

// GatewayRef 引用路由挂载的 Gateway；省略 Listener 时附着该网关下全部 Listener。
type GatewayRef struct {
	Gateway  string `json:"gateway"`
	Listener string `json:"listener,omitempty"`
}

// PathMatchType 表示请求路径的匹配方式。
type PathMatchType string

const (
	PathMatchExact  PathMatchType = "exact"
	PathMatchPrefix PathMatchType = "prefix"
)

// PathMatch 定义请求路径的匹配方式和值。
type PathMatch struct {
	Type  PathMatchType `json:"type,omitempty"`
	Value string        `json:"value,omitempty"`
}

// HTTPRouteMatch 是单个请求匹配条件；省略 Path 时匹配 prefix /。
type HTTPRouteMatch struct {
	Path *PathMatch `json:"path,omitempty"`
}

// HTTPTarget 引用同一命名空间内的 Backend 并声明相对分流权重。
type HTTPTarget struct {
	Backend string `json:"backend"`
	Weight  int32  `json:"weight,omitempty"`
}

// HTTPRouteRule 包含 OR 匹配条件和加权 Backend 目标集合。
type HTTPRouteRule struct {
	Name    string           `json:"name,omitempty"`
	Matches []HTTPRouteMatch `json:"matches,omitempty"`
	Targets []HTTPTarget     `json:"targets"`
}

// HTTPRoute 将 Gateway 的 HTTP 入口匹配到 Backend。
type HTTPRoute struct {
	Meta        ResourceMeta     `json:"meta"`
	DisplayName string           `json:"displayName"`
	GatewayRefs []GatewayRef     `json:"gatewayRefs"`
	Rules       []HTTPRouteRule  `json:"rules"`
	RateLimit   *RateLimitConfig `json:"rateLimit,omitempty"`
	Plugins     []PluginBinding  `json:"plugins,omitempty"`
}

// ClientAuthMode 表示下游调用方鉴权模式。
type ClientAuthMode string

const (
	ClientAuthModeNone     ClientAuthMode = "none"
	ClientAuthModeRequired ClientAuthMode = "required"
)

// ModelRouteAuthentication 定义模型路由的下游调用方鉴权模式与授权名单。
type ModelRouteAuthentication struct {
	Mode   ClientAuthMode    `json:"mode,omitempty"`
	Grants []ModelRouteGrant `json:"grants,omitempty"`
}

// ModelRouteGrant 保存一个调用方在当前模型路由内的访问授权。
type ModelRouteGrant struct {
	Consumer string   `json:"consumer"`
	Models   []string `json:"models,omitempty"`
}

// ModelTarget 引用同一命名空间内的 AIBackend，并可覆盖出站模型名、权重与故障降级优先级。
type ModelTarget struct {
	Backend       string `json:"backend"`
	ModelOverride string `json:"modelOverride,omitempty"`
	Weight        int32  `json:"weight,omitempty"`
	Priority      int32  `json:"priority,omitempty"`
}

// ModelRouteRule 声明一等模型名匹配列表与加权/分级 AIBackend 目标集合。
// Models 为空或 ["*"] 表示匹配全部模型。
type ModelRouteRule struct {
	Name    string        `json:"name,omitempty"`
	Models  []string      `json:"models,omitempty"`
	Targets []ModelTarget `json:"targets"`
}

// ModelRoute 将 Gateway 的模型请求匹配到 AIBackend。
type ModelRoute struct {
	Meta           ResourceMeta              `json:"meta"`
	DisplayName    string                    `json:"displayName"`
	GatewayRefs    []GatewayRef              `json:"gatewayRefs"`
	Rules          []ModelRouteRule          `json:"rules"`
	Authentication *ModelRouteAuthentication `json:"authentication,omitempty"`
	RateLimit      *RateLimitConfig          `json:"rateLimit,omitempty"`
	Plugins        []PluginBinding           `json:"plugins,omitempty"`
}

// MCPRouteAuthentication 声明 MCP 路由的下游调用方鉴权与工具授权名单。
type MCPRouteAuthentication struct {
	Mode   ClientAuthMode  `json:"mode"`
	Grants []MCPRouteGrant `json:"grants,omitempty"`
}

// MCPRouteGrant 引用同命名空间的调用方及可选工具白名单。
type MCPRouteGrant struct {
	Consumer string   `json:"consumer"`
	Tools    []string `json:"tools,omitempty"`
}

// MCPTarget 引用同一命名空间内的 MCPBackend，并声明该路由暴露的工具前缀与白名单。
type MCPTarget struct {
	Backend    string   `json:"backend"`
	ToolPrefix string   `json:"toolPrefix"`
	Tools      []string `json:"tools,omitempty"`
}

// MCPRoute 声明 Gateway 的 MCP 入口、一个或多个 MCPBackend 及调用方访问权限。
type MCPRoute struct {
	Meta           ResourceMeta            `json:"meta"`
	DisplayName    string                  `json:"displayName"`
	GatewayRefs    []GatewayRef            `json:"gatewayRefs"`
	Path           string                  `json:"path,omitempty"`
	Targets        []MCPTarget             `json:"targets"`
	Authentication *MCPRouteAuthentication `json:"authentication,omitempty"`
	RateLimit      *RateLimitConfig        `json:"rateLimit,omitempty"`
	Plugins        []PluginBinding         `json:"plugins,omitempty"`
}

// ValidateHTTPRoute 校验 HTTPRoute 的网关引用、加权规则、插件与限流策略。
func ValidateHTTPRoute(r *HTTPRoute) error {
	if r == nil {
		return errors.New("http route is required")
	}

	if err := validateRouteMeta(r.Meta, r.GatewayRefs); err != nil {
		return err
	}

	if len(r.Rules) == 0 {
		return errors.New("http route must define at least one rule")
	}

	for i, rule := range r.Rules {
		if len(rule.Targets) == 0 {
			return fmt.Errorf("rules[%d].targets must not be empty", i)
		}

		var weightSum int64
		for j, target := range rule.Targets {
			if err := ValidateDNS1123Label(target.Backend); err != nil {
				return fmt.Errorf("rules[%d].targets[%d].backend: %w", i, j, err)
			}

			if target.Weight < 0 || target.Weight > 1000 {
				return fmt.Errorf("rules[%d].targets[%d].weight must be between 0 and 1000", i, j)
			}

			w := target.Weight
			if w == 0 {
				w = 1
			}

			weightSum += int64(w)
		}

		if weightSum <= 0 {
			return fmt.Errorf("rules[%d].targets total weight must be positive", i)
		}

		for j, match := range rule.Matches {
			if match.Path == nil {
				continue
			}

			switch match.Path.Type {
			case "", PathMatchExact, PathMatchPrefix:
			default:
				return fmt.Errorf("rules[%d].matches[%d].path.type %q unsupported", i, j, match.Path.Type)
			}

			if match.Path.Value != "" && !strings.HasPrefix(match.Path.Value, "/") {
				return fmt.Errorf("rules[%d].matches[%d].path.value must start with /", i, j)
			}
		}
	}

	if err := validatePlugins(r.Plugins, false); err != nil {
		return err
	}

	return ValidateRateLimit(r.RateLimit, false)
}

// ValidateModelRoute 校验 ModelRoute 的网关引用、模型列表、目标权重优先级、插件与限流策略。
func ValidateModelRoute(r *ModelRoute) error {
	if r == nil {
		return errors.New("model route is required")
	}

	if err := validateRouteMeta(r.Meta, r.GatewayRefs); err != nil {
		return err
	}

	if len(r.Rules) == 0 {
		return errors.New("model route must define at least one rule")
	}

	for i, rule := range r.Rules {
		if err := validateRuleModels(i, rule.Models); err != nil {
			return err
		}

		if len(rule.Targets) == 0 || len(rule.Targets) > maxModelRouteTargets {
			return fmt.Errorf("rules[%d].targets must contain 1 to %d entries", i, maxModelRouteTargets)
		}

		for j, target := range rule.Targets {
			if err := ValidateDNS1123Label(target.Backend); err != nil {
				return fmt.Errorf("rules[%d].targets[%d].backend: %w", i, j, err)
			}

			if target.Weight < 1 || target.Weight > 1000 {
				return fmt.Errorf("rules[%d].targets[%d].weight must be between 1 and 1000", i, j)
			}

			if target.Priority < 0 || target.Priority > 10 {
				return fmt.Errorf("rules[%d].targets[%d].priority must be between 0 and 10", i, j)
			}
		}
	}

	if auth := r.Authentication; auth != nil {
		if err := validateAuthMode(auth.Mode); err != nil {
			return err
		}
	}

	if err := validatePlugins(r.Plugins, false); err != nil {
		return err
	}

	return ValidateRateLimit(r.RateLimit, true)
}

// ValidateMCPRoute 校验 MCPRoute 的网关引用、路径、工具前缀唯一性、插件与限流策略。
func ValidateMCPRoute(r *MCPRoute) error {
	if r == nil {
		return errors.New("mcp route is required")
	}

	if err := validateRouteMeta(r.Meta, r.GatewayRefs); err != nil {
		return err
	}

	if r.Path != "" && !strings.HasPrefix(r.Path, "/") {
		return errors.New("mcp route path must start with /")
	}

	if len(r.Targets) == 0 || len(r.Targets) > 16 {
		return errors.New("mcp route must reference 1 to 16 targets")
	}

	prefixes := make(map[string]struct{}, len(r.Targets))
	for i, target := range r.Targets {
		if err := ValidateDNS1123Label(target.Backend); err != nil {
			return fmt.Errorf("targets[%d].backend: %w", i, err)
		}

		if err := ValidateDNS1123Label(target.ToolPrefix); err != nil {
			return fmt.Errorf("targets[%d].toolPrefix: %w", i, err)
		}

		if _, dup := prefixes[target.ToolPrefix]; dup {
			return fmt.Errorf("duplicate toolPrefix %q", target.ToolPrefix)
		}

		prefixes[target.ToolPrefix] = struct{}{}
	}

	if auth := r.Authentication; auth != nil {
		if err := validateAuthMode(auth.Mode); err != nil {
			return err
		}
	}

	if err := validatePlugins(r.Plugins, false); err != nil {
		return err
	}

	return ValidateRateLimit(r.RateLimit, false)
}

func validateRuleModels(ruleIdx int, models []string) error {
	seen := make(map[string]struct{}, len(models))
	hasWildcard := false
	for j, raw := range models {
		model := strings.TrimSpace(raw)
		if model == "" {
			return fmt.Errorf("rules[%d].models[%d] must not be empty", ruleIdx, j)
		}

		if model == "*" {
			hasWildcard = true
		}

		if _, dup := seen[model]; dup {
			return fmt.Errorf("rules[%d].models contains duplicate model %q", ruleIdx, model)
		}

		seen[model] = struct{}{}
	}

	if hasWildcard && len(models) > 1 {
		return fmt.Errorf("rules[%d].models cannot mix wildcard \"*\" with specific models", ruleIdx)
	}

	return nil
}

func validateRouteMeta(meta ResourceMeta, gatewayRefs []GatewayRef) error {
	if err := ValidateDNS1123Label(meta.Namespace); err != nil {
		return fmt.Errorf("route namespace: %w", err)
	}

	if err := ValidateDNS1123Label(meta.Name); err != nil {
		return fmt.Errorf("route name: %w", err)
	}

	if len(gatewayRefs) == 0 {
		return errors.New("route must define at least one gatewayRef")
	}

	for i, ref := range gatewayRefs {
		if err := ValidateDNS1123Label(ref.Gateway); err != nil {
			return fmt.Errorf("gatewayRefs[%d].gateway: %w", i, err)
		}

		if ref.Listener != "" {
			if err := ValidateDNS1123Label(ref.Listener); err != nil {
				return fmt.Errorf("gatewayRefs[%d].listener: %w", i, err)
			}
		}
	}

	return nil
}

func validateAuthMode(mode ClientAuthMode) error {
	switch mode {
	case "", ClientAuthModeNone, ClientAuthModeRequired:
		return nil
	default:
		return fmt.Errorf("unsupported auth mode %q", mode)
	}
}
