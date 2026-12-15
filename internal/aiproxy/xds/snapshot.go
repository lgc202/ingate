package xds

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/lgc202/ingate/internal/pkg/aidataplane"
	aidataplanev1 "github.com/lgc202/ingate/internal/pkg/rpc/gen/aidataplane/v1"
)

var (
	// ErrModelRouteNotFound 表示指定 Listener 内没有命中的模型路由。
	ErrModelRouteNotFound = errors.New("model route not found")
	// ErrModelBackendUnavailable 表示首个命中路由的后端不可用，禁止跳到下一候选。
	ErrModelBackendUnavailable = errors.New("model backend unavailable")
	// ErrConsumerUnauthorized 表示下游调用方密钥缺失、格式非法、不存在、已停用或已过期。
	ErrConsumerUnauthorized = errors.New("consumer key unauthorized")
	// ErrConsumerForbidden 表示下游调用方密钥有效，但无权访问命中的路由或模型。
	ErrConsumerForbidden = errors.New("consumer key forbidden")
	// ErrMCPRouteNotFound 表示指定入口没有路径完全相等的 MCP 路由。
	ErrMCPRouteNotFound = errors.New("MCP route not found")
)

// Snapshot 是由一组已生效的 xDS 资源编译而成的不可变只读配置快照。
// 每次配置变更整体重建一份新快照并由 Client 原子替换，绝不修改已发布的快照，
// 从而允许并发请求无锁查询且在途请求始终看到同一份一致配置。
type Snapshot struct {
	entries             map[aidataplane.Entry]*entryView
	consumerKeys        map[string]map[[32]byte]consumerKey
	consumerRateLimits  map[consumerID]*RateLimit
	modelAuthorizations map[routeKey]map[string]map[string]bool
}

// RateLimitMetric 表示限流规则的计量维度。
type RateLimitMetric string

const (
	// RateLimitMetricRequests 表示按请求次数计量。
	RateLimitMetricRequests RateLimitMetric = "requests"
	// RateLimitMetricTokens 表示按 Token 用量计量。
	RateLimitMetricTokens RateLimitMetric = "tokens"
)

// RateLimitWindow 表示限流规则的时间窗口。
type RateLimitWindow string

const (
	// RateLimitWindowSecond 表示每秒限流窗口。
	RateLimitWindowSecond RateLimitWindow = "second"
	// RateLimitWindowMinute 表示每分钟限流窗口。
	RateLimitWindowMinute RateLimitWindow = "minute"
	// RateLimitWindowDay 表示 UTC 自然日限流窗口。
	RateLimitWindowDay RateLimitWindow = "day"
)

// RateLimit 保存路由或调用方的不可变限流与配额配置。
type RateLimit struct {
	FailClosed bool
	Rules      []RateLimitRule
}

// RateLimitRule 保存单条限流或配额规则的名称、维度、窗口与上限。
type RateLimitRule struct {
	Name   string
	Metric RateLimitMetric
	Window RateLimitWindow
	Limit  int64
}

// RateLimitContext 汇总单次请求命中的路由与调用方限流主体及规则，供限流客户端直接判定与回写。
type RateLimitContext struct {
	Namespace     string
	RouteName     string
	RouteLimit    *RateLimit
	ConsumerUID   string
	ConsumerLimit *RateLimit
}

// ModelResolution 是一次模型路由命中后的解析结果（路由标识、已验证调用方、共享限流上下文与可用候选上游列表）。
type ModelResolution struct {
	RouteName    string
	ConsumerName string
	RateLimit    RateLimitContext
	Targets      []ModelBackend
}

// ModelBackend 表示单个可用模型上游目标（协议、模型改写、网络目标、分流权重、优先级与出站凭据）。
type ModelBackend struct {
	Name              string
	Schema            aidataplane.APISchema
	ModelNameOverride string
	TargetName        string
	Weight            uint32
	Priority          uint32
	auth              authCredential
}

// Model 是 /v1/models 列表中的单个可见模型。ID 为对外模型名，CreatedAt 为路由创建时间戳（秒）。
type Model struct {
	ID        string
	CreatedAt int64
}

// MCPRoute 保存命中后的 MCP 路由、已验证调用方、限流上下文、工具白名单及有序的上游目标列表。
type MCPRoute struct {
	RouteName    string
	ConsumerName string
	RateLimit    RateLimitContext
	Targets      []MCPTarget
	allowedTools map[string]struct{}
	byPrefix     map[string]int
}

// MCPTarget 保存单个 MCP 上游目标的工具前缀、允许列表、固定后端路径、出口目标和出站凭据。
type MCPTarget struct {
	ToolPrefix         string
	Unavailable        bool
	NetworkBackendName string
	BackendPath        string
	TargetName         string
	allowedTools       map[string]struct{}
	auth               authCredential
}

type authCredential struct {
	header string
	prefix string
	apiKey string
}

type entryView struct {
	modelNamespaces map[string]struct{}
	exactModels     map[string]modelCandidate
	fallbackModel   *modelCandidate
	mcp             map[string]mcpCandidate
}

type modelCandidate struct {
	model               string
	all                 bool
	unavailable         bool
	requireConsumerAuth bool
	resolution          ModelResolution
	origin              *aidataplanev1.Origin
	ruleIndex           uint32
	matchIndex          int
}

type mcpCandidate struct {
	route               MCPRoute
	origin              *aidataplanev1.Origin
	requireConsumerAuth bool
	grants              map[string]map[string]struct{}
}

type consumerKey struct {
	consumerName string
	consumerUID  string
	expiresAt    time.Time
}

type consumerID struct {
	namespace string
	uid       string
}

type routeKey struct {
	namespace string
	name      string
	index     uint32
}

// ConsumerCredentials 保存下游调用方提交的鉴权请求头（Bearer 与可选 x-api-key）。
type ConsumerCredentials struct {
	Authorization []string
	APIKey        []string
}

// Provided 返回调用方是否提交了任意鉴权请求头。
func (c ConsumerCredentials) Provided() bool {
	return len(c.Authorization) > 0 || len(c.APIKey) > 0
}

// ResolveModel 根据入口、请求的模型名与调用方凭据解析目标模型路由与候选上游列表。
// 匹配顺序：先查精确模型名，再查通配兜底；受保护路由按 401 -> 403 -> 503 决策，避免未认证请求探测后端状态。
func (s *Snapshot) ResolveModel(
	entry aidataplane.Entry,
	modelName string,
	creds ConsumerCredentials,
	now time.Time,
) (ModelResolution, error) {
	view := s.entries[entry]
	if view == nil {
		return ModelResolution{}, fmt.Errorf("port %d host %q: %w", entry.Port, entry.HostName, ErrModelRouteNotFound)
	}

	candidate, found := view.exactModels[modelName]
	if !found {
		if view.fallbackModel == nil {
			return ModelResolution{}, fmt.Errorf("port %d host %q: %w", entry.Port, entry.HostName, ErrModelRouteNotFound)
		}

		candidate = *view.fallbackModel
	}

	resolution := candidate.resolution
	if candidate.requireConsumerAuth {
		key, ok := s.authenticateConsumerCredentials(candidate.origin.Namespace, creds, now)
		if !ok {
			return ModelResolution{}, fmt.Errorf("route %q: %w", resolution.RouteName, ErrConsumerUnauthorized)
		}

		if !s.modelAuthorized(candidate.origin, key.consumerName, modelName) {
			return ModelResolution{}, fmt.Errorf("route %q: %w", resolution.RouteName, ErrConsumerForbidden)
		}

		resolution.ConsumerName = key.consumerName
		resolution.RateLimit.ConsumerUID = key.consumerUID
		if key.consumerUID != "" {
			resolution.RateLimit.ConsumerLimit = s.consumerRateLimits[consumerID{namespace: candidate.origin.Namespace, uid: key.consumerUID}]
		}
	}

	if candidate.unavailable || len(resolution.Targets) == 0 {
		return ModelResolution{RouteName: resolution.RouteName, ConsumerName: resolution.ConsumerName},
			fmt.Errorf("route %q: %w", resolution.RouteName, ErrModelBackendUnavailable)
	}

	return resolution, nil
}

// ListModels 返回指定入口下调用方可见的显式模型列表（不含通配规则和不可用后端），按 ID 字典序排列。
func (s *Snapshot) ListModels(entry aidataplane.Entry, creds ConsumerCredentials, now time.Time) ([]Model, error) {
	view := s.entries[entry]
	if view == nil || len(view.modelNamespaces) == 0 {
		return nil, fmt.Errorf("port %d host %q: %w", entry.Port, entry.HostName, ErrModelRouteNotFound)
	}

	var keys map[string]consumerKey
	if creds.Provided() {
		token, ok := parseConsumerToken(creds)
		if !ok {
			return nil, ErrConsumerUnauthorized
		}

		digest := sha256.Sum256([]byte(token))
		keys = make(map[string]consumerKey)
		for namespace := range view.modelNamespaces {
			if key, found := s.lookupConsumerKey(namespace, digest, now); found {
				keys[namespace] = key
			}
		}

		if len(keys) == 0 {
			return nil, ErrConsumerUnauthorized
		}
	}

	models := make([]Model, 0, len(view.exactModels))
	for name, candidate := range view.exactModels {
		if candidate.unavailable {
			continue
		}

		if candidate.requireConsumerAuth {
			key, found := keys[candidate.origin.Namespace]
			if !found || !s.modelAuthorized(candidate.origin, key.consumerName, name) {
				continue
			}
		}

		models = append(models, Model{ID: name, CreatedAt: candidate.origin.CreationTime.GetSeconds()})
	}

	slices.SortFunc(models, func(a, b Model) int { return strings.Compare(a.ID, b.ID) })

	return models, nil
}

// ResolveMCP 按入口与完整路径精确匹配 MCP 路由，并在启用调用方鉴权时校验 401/403。
func (s *Snapshot) ResolveMCP(
	entry aidataplane.Entry,
	path string,
	authorization []string,
	now time.Time,
) (MCPRoute, error) {
	view := s.entries[entry]
	if view == nil {
		return MCPRoute{}, fmt.Errorf("port %d host %q path %q: %w", entry.Port, entry.HostName, path, ErrMCPRouteNotFound)
	}

	candidate, exists := view.mcp[path]
	if !exists {
		return MCPRoute{}, fmt.Errorf("port %d host %q path %q: %w", entry.Port, entry.HostName, path, ErrMCPRouteNotFound)
	}

	route := candidate.route
	if candidate.requireConsumerAuth {
		key, ok := s.authenticateConsumer(candidate.origin.Namespace, authorization, now)
		if !ok {
			return MCPRoute{RouteName: route.RouteName},
				fmt.Errorf("route %q: %w", route.RouteName, ErrConsumerUnauthorized)
		}

		tools, granted := candidate.grants[key.consumerName]
		if !granted {
			return MCPRoute{RouteName: route.RouteName, ConsumerName: key.consumerName},
				fmt.Errorf("route %q: %w", route.RouteName, ErrConsumerForbidden)
		}

		route.ConsumerName = key.consumerName
		route.RateLimit.ConsumerUID = key.consumerUID
		if key.consumerUID != "" {
			route.RateLimit.ConsumerLimit = s.consumerRateLimits[consumerID{namespace: candidate.origin.Namespace, uid: key.consumerUID}]
		}

		route.allowedTools = tools
	}

	return route, nil
}

// HasRules 返回当前配置在指定维度下是否包含生效规则。
func (r *RateLimit) HasRules(includeTokens bool) bool {
	if r == nil {
		return false
	}

	if includeTokens {
		return len(r.Rules) > 0
	}

	for _, rule := range r.Rules {
		if rule.Metric == RateLimitMetricRequests {
			return true
		}
	}

	return false
}

// HasTokenRules 返回当前限流配置是否包含 Token 维度规则。
func (r *RateLimit) HasTokenRules() bool {
	if r == nil {
		return false
	}

	for _, rule := range r.Rules {
		if rule.Metric == RateLimitMetricTokens {
			return true
		}
	}

	return false
}

// HasRules 返回路由或调用方在指定维度下是否存在生效限流规则。
func (c RateLimitContext) HasRules(includeTokens bool) bool {
	return c.RouteLimit.HasRules(includeTokens) || (c.ConsumerUID != "" && c.ConsumerLimit.HasRules(includeTokens))
}

// FailClosed 返回在指定维度下生效的限流主体中，是否任意一方要求故障拒绝。
func (c RateLimitContext) FailClosed(includeTokens bool) bool {
	return (c.RouteLimit.HasRules(includeTokens) && c.RouteLimit.FailClosed) ||
		(c.ConsumerUID != "" && c.ConsumerLimit.HasRules(includeTokens) && c.ConsumerLimit.FailClosed)
}

// HasTokenRules 返回路由或调用方限流配置中是否包含 Token 维度规则。
func (c RateLimitContext) HasTokenRules() bool {
	return c.RouteLimit.HasTokenRules() || (c.ConsumerUID != "" && c.ConsumerLimit.HasTokenRules())
}

// ApplyAuthentication 向出站请求头写入该模型后端的上游认证凭据。
func (b ModelBackend) ApplyAuthentication(header http.Header) {
	b.auth.apply(header)
}

// ApplyAuthentication 向出站请求头写入该 MCP 目标的上游认证凭据。
func (t MCPTarget) ApplyAuthentication(header http.Header) {
	t.auth.apply(header)
}

// AllowsUpstreamTool 检查上游原始工具名是否在目标的路由白名单中（空白名单表示放行全部）。
func (t MCPTarget) AllowsUpstreamTool(name string) bool {
	_, allowed := t.allowedTools[name]

	return len(t.allowedTools) == 0 || allowed
}

// AllowsConsumerTool 检查对外暴露的工具名（prefix__tool）是否被当前调用方授权允许。
func (r MCPRoute) AllowsConsumerTool(name string) bool {
	_, allowed := r.allowedTools[name]

	return len(r.allowedTools) == 0 || allowed
}

// TargetForPrefix 按工具前缀查找路由下对应的上游目标。
func (r MCPRoute) TargetForPrefix(prefix string) (MCPTarget, bool) {
	index, ok := r.byPrefix[prefix]
	if !ok {
		return MCPTarget{}, false
	}

	return r.Targets[index], true
}

func (a authCredential) apply(header http.Header) {
	if a.header != "" && a.apiKey != "" {
		header.Set(a.header, a.prefix+a.apiKey)
	}
}

func (s *Snapshot) authenticateConsumer(namespace string, authorization []string, now time.Time) (consumerKey, bool) {
	return s.authenticateConsumerCredentials(namespace, ConsumerCredentials{Authorization: authorization}, now)
}

func (s *Snapshot) authenticateConsumerCredentials(
	namespace string,
	creds ConsumerCredentials,
	now time.Time,
) (consumerKey, bool) {
	token, ok := parseConsumerToken(creds)
	if !ok {
		return consumerKey{}, false
	}

	return s.lookupConsumerKey(namespace, sha256.Sum256([]byte(token)), now)
}

func (s *Snapshot) lookupConsumerKey(namespace string, digest [32]byte, now time.Time) (consumerKey, bool) {
	key, ok := s.consumerKeys[namespace][digest]
	if !ok || (!key.expiresAt.IsZero() && !now.Before(key.expiresAt)) {
		return consumerKey{}, false
	}

	return key, true
}

func (s *Snapshot) modelAuthorized(origin *aidataplanev1.Origin, consumerName, modelName string) bool {
	models, found := s.modelAuthorizations[routeKey{namespace: origin.Namespace, name: origin.Name}][consumerName]

	return found && (len(models) == 0 || models[modelName])
}

// buildSnapshot 分三遍从全量 xDS 资源直接构建不可变快照：
// 1. 收集入口、调用方密钥表与模型授权表；
// 2. 将模型规则与 MCP 路由挂载到已声明入口，校验引用完整与无重复；
// 3. 按“精确匹配优先、来源时间与名称兜底”冻结每个入口的模型查询表。
func buildSnapshot(resources map[string]*aidataplanev1.Resource) (*Snapshot, error) {
	entries := make(map[aidataplane.Entry]*entryView)
	consumerKeys := make(map[string]map[[32]byte]consumerKey)
	consumerRateLimits := make(map[consumerID]*RateLimit)
	modelAuths := make(map[routeKey]map[string]map[string]bool)

	for name, resource := range resources {
		switch payload := resource.Payload.(type) {
		case *aidataplanev1.Resource_Entry:
			key := aidataplane.Entry{Port: payload.Entry.Port, HostName: payload.Entry.HostName}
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
	entries map[aidataplane.Entry]*entryView,
) (map[aidataplane.Entry][]modelCandidate, error) {
	modelByEntry := make(map[aidataplane.Entry][]modelCandidate, len(entries))
	seenModels := make(map[aidataplane.Entry]map[routeKey]bool, len(entries))
	seenMCP := make(map[aidataplane.Entry]map[routeKey]bool, len(entries))

	for name, resource := range resources {
		switch payload := resource.Payload.(type) {
		case *aidataplanev1.Resource_ModelRule:
			rule := payload.ModelRule
			id := routeKey{namespace: rule.GetOrigin().GetNamespace(), name: rule.GetOrigin().GetName(), index: rule.RuleIndex}
			for _, ref := range rule.EntryRefs {
				entry := aidataplane.Entry{Port: ref.Port, HostName: ref.HostName}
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
				entry := aidataplane.Entry{Port: ref.Port, HostName: ref.HostName}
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

func markSeen(seen map[aidataplane.Entry]map[routeKey]bool, entry aidataplane.Entry, id routeKey) bool {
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
		var schema aidataplane.APISchema
		switch target.GetSchema().GetName() {
		case aidataplanev1.APISchemaName_API_SCHEMA_NAME_OPENAI:
			schema = aidataplane.APISchema{Name: aidataplane.APISchemaOpenAI, Prefix: target.Schema.Prefix}
		case aidataplanev1.APISchemaName_API_SCHEMA_NAME_ANTHROPIC:
			schema = aidataplane.APISchema{Name: aidataplane.APISchemaAnthropic, Prefix: target.Schema.Prefix}
		default:
			continue
		}

		auth, ok := resolveAuth(target.AuthenticationRef, target.AuthenticationHeader, target.AuthenticationPrefix, resources)
		if !ok {
			continue
		}

		resolvedTargets = append(resolvedTargets, ModelBackend{
			Name:              target.BindingName,
			Schema:            schema,
			ModelNameOverride: target.ModelNameOverride,
			TargetName:        target.TargetName,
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
