package snapshot

import (
	"cmp"
	"encoding/hex"
	"fmt"
	"slices"
	"strings"

	"github.com/lgc202/ingate/internal/pkg/gateway"
	aidataplanev1 "github.com/lgc202/ingate/internal/pkg/rpc/gen/aidataplane/v1"
)

// CompileResources 从 xDS 资源集合直接构建只读快照（供运行时与测试共享）。
func CompileResources(resources map[string]*aidataplanev1.Resource) (*Snapshot, error) {
	return buildSnapshot(resources)
}

// buildSnapshot 分三遍从全量 xDS 资源直接构建不可变快照：
// 1. 收集入口、调用方密钥表与模型授权表；
// 2. 将模型规则与 MCP 路由挂载到已声明入口，校验引用完整与无重复；
// 3. 按“精确匹配优先、来源时间与名称兜底”冻结每个入口的模型查询表。
func buildSnapshot(resources map[string]*aidataplanev1.Resource) (*Snapshot, error) {
	entries := make(map[Entry]*entryView)
	consumerKeys := make(map[string]map[[32]byte]consumerKey)
	consumerRateLimits := make(map[consumerID]*RateLimit)
	modelAuths := make(map[routeKey]map[string]map[string]bool)
	accountRules := make(map[accountRuleKey]AccountRule)
	blockedAccounts := make(map[blockedAccountKey]BlockedAccount)
	httpRoutePolicies := make(map[httpRoutePolicyKey]HTTPRoutePolicy)
	modelPricings := make(map[modelPricingKey]ModelPricing)
	budgetPolicies := make(map[budgetPolicyKey]BudgetPolicy)

	for name, resource := range resources {
		switch payload := resource.Payload.(type) {
		case *aidataplanev1.Resource_Entry:
			key := Entry{Port: payload.Entry.Port, HostName: payload.Entry.HostName}
			if _, exists := entries[key]; exists {
				return nil, fmt.Errorf("entry_cardinality: resource %q", key.HostName)
			}

			entries[key] = &entryView{
				modelNamespaces: make(map[string]struct{}),
				exactModels:     make(map[string]modelCandidate),
				mcp:             make(map[string]mcpCandidate),
			}
		case *aidataplanev1.Resource_ConsumerKey:
			if err := addConsumerKey(consumerKeys, name, payload.ConsumerKey); err != nil {
				return nil, err
			}
		case *aidataplanev1.Resource_ConsumerRateLimit:
			if err := addConsumerRateLimit(consumerRateLimits, name, payload.ConsumerRateLimit); err != nil {
				return nil, err
			}
		case *aidataplanev1.Resource_ModelRouteAuthorization:
			if err := addModelAuthorization(modelAuths, name, payload.ModelRouteAuthorization); err != nil {
				return nil, err
			}
		case *aidataplanev1.Resource_AccountRule:
			addAccountRule(accountRules, payload.AccountRule)
		case *aidataplanev1.Resource_BlockedAccount:
			addBlockedAccount(blockedAccounts, payload.BlockedAccount)
		case *aidataplanev1.Resource_HttpRoutePolicy:
			addHTTPRoutePolicy(httpRoutePolicies, payload.HttpRoutePolicy)
		case *aidataplanev1.Resource_ModelPricing:
			addModelPricing(modelPricings, payload.ModelPricing)
		case *aidataplanev1.Resource_BudgetPolicy:
			addBudgetPolicy(budgetPolicies, payload.BudgetPolicy)
		}
	}

	modelByEntry, err := mountRoutes(resources, entries)
	if err != nil {
		return nil, err
	}

	for entry, candidates := range modelByEntry {
		slices.SortFunc(candidates, compareModelCandidates)
		view := entries[entry]
		for _, candidate := range candidates {
			if candidate.all {
				view.fallbackModel = &candidate
				break
			}

			if _, exists := view.exactModels[candidate.model]; !exists {
				view.exactModels[candidate.model] = candidate
			}
		}
	}

	return &Snapshot{
		entries:             entries,
		consumerKeys:        consumerKeys,
		consumerRateLimits:  consumerRateLimits,
		modelAuthorizations: modelAuths,
		accountRules:        accountRules,
		blockedAccounts:     blockedAccounts,
		httpRoutePolicies:   httpRoutePolicies,
		modelPricings:       modelPricings,
		budgetPolicies:      budgetPolicies,
	}, nil
}

func addConsumerKey(
	dst map[string]map[[32]byte]consumerKey,
	resourceName string,
	ck *aidataplanev1.ConsumerKey,
) error {
	var digest [32]byte
	if len(ck.KeyHash) != hex.EncodedLen(len(digest)) {
		return fmt.Errorf("invalid_key_hash_length: resource %q", resourceName)
	}

	if _, err := hex.Decode(digest[:], []byte(ck.KeyHash)); err != nil {
		return fmt.Errorf("invalid_key_hash: resource %q", resourceName)
	}

	nsKeys := dst[ck.Namespace]
	if nsKeys == nil {
		nsKeys = make(map[[32]byte]consumerKey)
		dst[ck.Namespace] = nsKeys
	}

	if _, exists := nsKeys[digest]; exists {
		return fmt.Errorf("duplicate_key_hash: resource %q", resourceName)
	}

	item := consumerKey{
		consumerName: ck.ConsumerName,
		consumerUID:  ck.ConsumerUid,
	}
	if ck.ExpiresAt != nil {
		item.expiresAt = ck.ExpiresAt.AsTime()
	}

	nsKeys[digest] = item

	return nil
}

func addConsumerRateLimit(
	dst map[consumerID]*RateLimit,
	resourceName string,
	rl *aidataplanev1.ConsumerRateLimit,
) error {
	if rl.GetNamespace() == "" || rl.GetConsumerUid() == "" {
		return fmt.Errorf("invalid_consumer_rate_limit: resource %q", resourceName)
	}

	id := consumerID{namespace: rl.GetNamespace(), uid: rl.GetConsumerUid()}
	if _, exists := dst[id]; exists {
		return fmt.Errorf("duplicate_consumer_rate_limit: resource %q", resourceName)
	}

	if compiled := compileRateLimit(rl.GetRateLimit()); compiled != nil {
		dst[id] = compiled
	}

	return nil
}

func compileRateLimit(cfg *aidataplanev1.RateLimitConfig) *RateLimit {
	if cfg == nil || len(cfg.GetRules()) == 0 {
		return nil
	}

	rules := make([]RateLimitRule, 0, len(cfg.GetRules()))
	for _, item := range cfg.GetRules() {
		if item.GetName() == "" || item.GetLimit() <= 0 {
			continue
		}

		var metric RateLimitMetric
		var window RateLimitWindow
		switch item.GetMetric() {
		case aidataplanev1.RateLimitMetric_RATE_LIMIT_METRIC_REQUESTS:
			metric = RateLimitMetricRequests
			switch item.GetWindow() {
			case aidataplanev1.RateLimitWindow_RATE_LIMIT_WINDOW_SECOND:
				window = RateLimitWindowSecond
			case aidataplanev1.RateLimitWindow_RATE_LIMIT_WINDOW_MINUTE:
				window = RateLimitWindowMinute
			default:
				continue
			}
		case aidataplanev1.RateLimitMetric_RATE_LIMIT_METRIC_TOKENS:
			metric = RateLimitMetricTokens
			switch item.GetWindow() {
			case aidataplanev1.RateLimitWindow_RATE_LIMIT_WINDOW_MINUTE:
				window = RateLimitWindowMinute
			case aidataplanev1.RateLimitWindow_RATE_LIMIT_WINDOW_DAY:
				window = RateLimitWindowDay
			default:
				continue
			}
		default:
			continue
		}

		rules = append(rules, RateLimitRule{
			Name:   item.GetName(),
			Metric: metric,
			Window: window,
			Limit:  item.GetLimit(),
		})
	}

	if len(rules) == 0 {
		return nil
	}

	return &RateLimit{
		FailClosed: cfg.GetFailureMode() == aidataplanev1.RateLimitFailureMode_RATE_LIMIT_FAILURE_MODE_FAIL_CLOSED,
		Rules:      rules,
	}
}

func addModelAuthorization(
	dst map[routeKey]map[string]map[string]bool,
	resourceName string,
	auth *aidataplanev1.ModelRouteAuthorization,
) error {
	rk := routeKey{namespace: auth.Namespace, name: auth.RouteName}
	if _, exists := dst[rk]; exists {
		return fmt.Errorf("duplicate_model_authorization: resource %q", resourceName)
	}

	byConsumer := make(map[string]map[string]bool, len(auth.Grants))
	for _, grant := range auth.Grants {
		models := make(map[string]bool, len(grant.Models))
		for _, m := range grant.Models {
			models[m] = true
		}

		byConsumer[grant.ConsumerName] = models
	}

	dst[rk] = byConsumer

	return nil
}

func mountRoutes(
	resources map[string]*aidataplanev1.Resource,
	entries map[Entry]*entryView,
) (map[Entry][]modelCandidate, error) {
	modelByEntry := make(map[Entry][]modelCandidate, len(entries))
	seenModels := make(map[Entry]map[routeKey]bool, len(entries))
	seenMCP := make(map[Entry]map[routeKey]bool, len(entries))

	for name, resource := range resources {
		switch payload := resource.Payload.(type) {
		case *aidataplanev1.Resource_ModelRule:
			rule := payload.ModelRule
			id := routeKey{namespace: rule.GetOrigin().GetNamespace(), name: rule.GetOrigin().GetName(), index: rule.RuleIndex}
			for _, ref := range rule.EntryRefs {
				entry := Entry{Port: ref.Port, HostName: ref.HostName}
				view := entries[entry]
				if view == nil {
					return nil, fmt.Errorf("entry_cardinality: resource %q", entry.HostName)
				}

				if !markSeen(seenModels, entry, id) {
					return nil, fmt.Errorf("duplicate_model_rule: resource %q", name)
				}

				view.modelNamespaces[rule.GetOrigin().GetNamespace()] = struct{}{}
				modelByEntry[entry] = appendModelCandidates(modelByEntry[entry], rule, resources)
			}
		case *aidataplanev1.Resource_McpRoute:
			route := payload.McpRoute
			id := routeKey{namespace: route.GetOrigin().GetNamespace(), name: route.GetOrigin().GetName()}
			candidate := buildMCPCandidate(route, resources)
			for _, ref := range route.EntryRefs {
				entry := Entry{Port: ref.Port, HostName: ref.HostName}
				view := entries[entry]
				if view == nil {
					return nil, fmt.Errorf("entry_cardinality: resource %q", entry.HostName)
				}

				if !markSeen(seenMCP, entry, id) {
					return nil, fmt.Errorf("duplicate_mcp_route: resource %q", name)
				}

				if prev, exists := view.mcp[route.Path]; !exists || compareOrigins(candidate.origin, prev.origin) < 0 {
					view.mcp[route.Path] = candidate
				}
			}
		}
	}

	return modelByEntry, nil
}

func markSeen(seen map[Entry]map[routeKey]bool, entry Entry, id routeKey) bool {
	keys := seen[entry]
	if keys == nil {
		keys = make(map[routeKey]bool)
		seen[entry] = keys
	}

	if keys[id] {
		return false
	}

	keys[id] = true

	return true
}

func resolveAuth(
	ref, header, prefix string,
	resources map[string]*aidataplanev1.Resource,
) (authCredential, bool) {
	if ref == "" {
		return authCredential{}, true
	}

	auth := resources[ref].GetAuthentication()
	if auth == nil {
		return authCredential{}, false
	}

	return authCredential{header: header, prefix: prefix, apiKey: auth.ApiKey}, true
}

func appendModelCandidates(
	dst []modelCandidate,
	rule *aidataplanev1.ModelRule,
	resources map[string]*aidataplanev1.Resource,
) []modelCandidate {
	routeLimit := compileRateLimit(rule.GetRateLimit())
	rawTargets := rule.GetTargets().GetTargets()
	resolvedTargets := make([]ModelBackend, 0, len(rawTargets))
	for _, target := range rawTargets {
		var provider gateway.AIProvider
		switch target.GetSchema().GetName() {
		case aidataplanev1.APISchemaName_API_SCHEMA_NAME_OPENAI:
			provider = gateway.AIProviderOpenAI
		case aidataplanev1.APISchemaName_API_SCHEMA_NAME_ANTHROPIC:
			provider = gateway.AIProviderAnthropic
		default:
			continue
		}

		auth, ok := resolveAuth(target.AuthenticationRef, target.AuthenticationHeader, target.AuthenticationPrefix, resources)
		if !ok {
			continue
		}

		resolvedTargets = append(resolvedTargets, ModelBackend{
			Name:              target.BindingName,
			Provider:          provider,
			BasePath:          target.GetSchema().GetPrefix(),
			ModelNameOverride: target.ModelNameOverride,
			TargetName:        target.TargetName,
			DirectHost:        target.DirectHost,
			Weight:            target.Weight,
			Priority:          target.Priority,
			auth:              auth,
		})
	}

	unavailable := rule.GetUnavailable() != nil || len(resolvedTargets) == 0
	for index, match := range rule.Matches {
		candidate := modelCandidate{
			model:               match.GetExact(),
			all:                 match.GetAll() != nil,
			unavailable:         unavailable,
			requireConsumerAuth: rule.RequireConsumerAuth,
			origin:              rule.Origin,
			ruleIndex:           rule.RuleIndex,
			matchIndex:          index,
			resolution: ModelResolution{
				RouteName: fmt.Sprintf("%s/%s/rule/%d/match/%d", rule.GetOrigin().GetNamespace(), rule.GetOrigin().GetName(), rule.RuleIndex, index),
				RateLimit: RateLimitContext{
					Namespace:  rule.GetOrigin().GetNamespace(),
					RouteName:  rule.GetOrigin().GetName(),
					RouteLimit: routeLimit,
				},
				Targets: resolvedTargets,
			},
		}

		dst = append(dst, candidate)
	}

	return dst
}

func buildMCPCandidate(route *aidataplanev1.MCPRoute, resources map[string]*aidataplanev1.Resource) mcpCandidate {
	candidate := mcpCandidate{
		origin:              route.Origin,
		requireConsumerAuth: route.GetRequireConsumerAuth(),
		grants:              make(map[string]map[string]struct{}, len(route.Grants)),
		route: MCPRoute{
			RouteName: route.GetOrigin().GetNamespace() + "/" + route.GetOrigin().GetName(),
			RateLimit: RateLimitContext{
				Namespace:  route.GetOrigin().GetNamespace(),
				RouteName:  route.GetOrigin().GetName(),
				RouteLimit: compileRateLimit(route.GetRateLimit()),
			},
			Targets:  make([]MCPTarget, len(route.Targets)),
			byPrefix: make(map[string]int, len(route.Targets)),
		},
	}
	for _, grant := range route.Grants {
		candidate.grants[grant.ConsumerName] = toStringSet(grant.Tools)
	}

	for i, t := range route.Targets {
		resolved := MCPTarget{ToolPrefix: t.ToolPrefix, allowedTools: toStringSet(t.AllowedTools)}
		if endpoint := t.GetEndpoint(); endpoint == nil {
			resolved.Unavailable = true
		} else {
			resolved.NetworkBackendName = endpoint.NetworkBackendName
			resolved.BackendPath = endpoint.BackendPath
			resolved.TargetName = endpoint.TargetName
			auth, ok := resolveAuth(endpoint.AuthenticationRef, endpoint.AuthenticationHeader, endpoint.AuthenticationPrefix, resources)
			if !ok {
				resolved.Unavailable = true
			} else {
				resolved.auth = auth
			}
		}

		candidate.route.Targets[i] = resolved
		candidate.route.byPrefix[t.ToolPrefix] = i
	}

	return candidate
}

func compareModelCandidates(a, b modelCandidate) int {
	if a.all != b.all {
		if a.all {
			return 1
		}

		return -1
	}

	if order := compareOrigins(a.origin, b.origin); order != 0 {
		return order
	}

	if order := cmp.Compare(a.ruleIndex, b.ruleIndex); order != 0 {
		return order
	}

	return cmp.Compare(a.matchIndex, b.matchIndex)
}

func compareOrigins(a, b *aidataplanev1.Origin) int {
	if order := a.GetCreationTime().AsTime().Compare(b.GetCreationTime().AsTime()); order != 0 {
		return order
	}

	if order := cmp.Compare(a.GetNamespace(), b.GetNamespace()); order != 0 {
		return order
	}

	return cmp.Compare(a.GetName(), b.GetName())
}

func parseConsumerToken(creds ConsumerCredentials) (string, bool) {
	if len(creds.Authorization) > 0 {
		return parseBearerToken(creds.Authorization)
	}

	if len(creds.APIKey) != 1 {
		return "", false
	}

	token := strings.TrimSpace(creds.APIKey[0])
	if token == "" || strings.ContainsAny(token, " \t\r\n") {
		return "", false
	}

	return token, true
}

func parseBearerToken(headers []string) (string, bool) {
	if len(headers) != 1 {
		return "", false
	}

	scheme, rest, ok := strings.Cut(strings.TrimSpace(headers[0]), " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") {
		return "", false
	}

	token := strings.TrimSpace(rest)
	if token == "" || strings.ContainsAny(token, " \t\r\n") {
		return "", false
	}

	return token, true
}

func toStringSet(names []string) map[string]struct{} {
	if len(names) == 0 {
		return nil
	}

	set := make(map[string]struct{}, len(names))
	for _, name := range names {
		set[name] = struct{}{}
	}

	return set
}
