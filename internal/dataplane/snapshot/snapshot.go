// Package snapshot 管理数据面通过 Delta ADS 订阅的不可变配置快照（默认内存态，可选 KEK 加密落盘）。
package snapshot

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/lgc202/ingate/internal/pkg/gateway"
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
	entries             map[Entry]*entryView
	consumerKeys        map[string]map[[32]byte]consumerKey
	consumerRateLimits  map[consumerID]*RateLimit
	modelAuthorizations map[routeKey]map[string]map[string]bool
	accountRules        map[accountRuleKey]AccountRule
	blockedAccounts     map[blockedAccountKey]BlockedAccount
	httpRoutePolicies   map[httpRoutePolicyKey]HTTPRoutePolicy
	modelPricings       map[modelPricingKey]ModelPricing
	budgetPolicies      map[budgetPolicyKey]BudgetPolicy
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
	ConsumerName  string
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

// ModelBackend 表示单个可用模型上游目标（协议、路径前缀、模型改写、网络目标、分流权重、优先级与出站凭据）。
type ModelBackend struct {
	Name              string
	Provider          gateway.AIProvider
	BasePath          string
	ModelNameOverride string
	TargetName        string
	DirectHost        string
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

// ConsumerCredentials 保存下游调用方提交的鉴权请求头（Bearer 与可选 x-api-key）。
type ConsumerCredentials struct {
	Authorization []string
	APIKey        []string
}

// ConsumerIdentity 表示经 EdgeSnapshot 校验通过的调用方身份与关联限流策略。
type ConsumerIdentity struct {
	Namespace    string
	ConsumerName string
	ConsumerUID  string
	RateLimit    *RateLimit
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

// Provided 返回调用方是否提交了任意鉴权请求头。
func (c ConsumerCredentials) Provided() bool {
	return len(c.Authorization) > 0 || len(c.APIKey) > 0
}

// AuthenticateConsumer 供 edge/extproc 按明文密钥或 Authorization Bearer 校验调用方身份。
func (s *Snapshot) AuthenticateConsumer(namespace string, authorization []string, now time.Time) (ConsumerIdentity, bool) {
	ck, ok := s.authenticateConsumer(namespace, authorization, now)
	if !ok {
		return ConsumerIdentity{}, false
	}

	return ConsumerIdentity{
		Namespace:    namespace,
		ConsumerName: ck.consumerName,
		ConsumerUID:  ck.consumerUID,
		RateLimit:    s.consumerRateLimits[consumerID{namespace: namespace, uid: ck.consumerUID}],
	}, true
}

// ResolveModel 根据入口、请求的模型名与调用方凭据解析目标模型路由与候选上游列表。
// 匹配顺序：先查精确模型名，再查通配兜底；受保护路由按 401 -> 403 -> 503 决策，避免未认证请求探测后端状态。
func (s *Snapshot) ResolveModel(
	entry Entry,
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
		resolution.RateLimit.ConsumerName = key.consumerName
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
func (s *Snapshot) ListModels(entry Entry, creds ConsumerCredentials, now time.Time) ([]Model, error) {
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
	entry Entry,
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
