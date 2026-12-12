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

	aidataplanev1 "github.com/lgc202/ingate/api/aidataplane/v1"
	"github.com/lgc202/ingate/internal/pkg/aidataplane"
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
	modelAuthorizations map[routeKey]map[string]map[string]bool
}

// ModelBackend 是一次模型路由命中后的完整上游绑定（协议、模型改写、网络目标与出站凭据）。
type ModelBackend struct {
	RouteName         string
	ConsumerName      string
	Name              string
	Schema            aidataplane.APISchema
	ModelNameOverride string
	TargetName        string
	auth              authCredential
}

// Model 是 /v1/models 列表中的单个可见模型。ID 为对外模型名，CreatedAt 为路由创建时间戳（秒）。
type Model struct {
	ID        string
	CreatedAt int64
}

// MCPRoute 保存命中后的 MCP 路由、已验证调用方、工具白名单及有序的上游目标列表。
type MCPRoute struct {
	RouteName    string
	ConsumerName string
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
	backend             ModelBackend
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
	expiresAt    time.Time
}

type routeKey struct {
	namespace string
	name      string
	index     uint32
}

// ResolveModel 根据入口、请求的模型名与调用方 Authorization 头解析目标模型后端。
// 匹配顺序：先查精确模型名，再查通配兜底；受保护路由按 401 -> 403 -> 503 决策，避免未认证请求探测后端状态。
func (s *Snapshot) ResolveModel(
	entry aidataplane.Entry,
	modelName string,
	authorization []string,
	now time.Time,
) (ModelBackend, error) {
	view := s.entries[entry]
	if view == nil {
		return ModelBackend{}, fmt.Errorf("port %d host %q: %w", entry.Port, entry.HostName, ErrModelRouteNotFound)
	}

	candidate, found := view.exactModels[modelName]
	if !found {
		if view.fallbackModel == nil {
			return ModelBackend{}, fmt.Errorf("port %d host %q: %w", entry.Port, entry.HostName, ErrModelRouteNotFound)
		}

		candidate = *view.fallbackModel
	}

	backend := candidate.backend
	if candidate.requireConsumerAuth {
		consumerName, ok := s.authenticateConsumer(candidate.origin.Namespace, authorization, now)
		if !ok {
			return ModelBackend{}, fmt.Errorf("route %q: %w", backend.RouteName, ErrConsumerUnauthorized)
		}

		if !s.modelAuthorized(candidate.origin, consumerName, modelName) {
			return ModelBackend{}, fmt.Errorf("route %q: %w", backend.RouteName, ErrConsumerForbidden)
		}

		backend.ConsumerName = consumerName
	}

	if candidate.unavailable {
		return ModelBackend{RouteName: backend.RouteName, ConsumerName: backend.ConsumerName},
			fmt.Errorf("route %q: %w", backend.RouteName, ErrModelBackendUnavailable)
	}

	return backend, nil
}

// ListModels 返回指定入口下调用方可见的显式模型列表（不含通配规则和不可用后端），按 ID 字典序排列。
func (s *Snapshot) ListModels(entry aidataplane.Entry, authorization []string, now time.Time) ([]Model, error) {
	view := s.entries[entry]
	if view == nil || len(view.modelNamespaces) == 0 {
		return nil, fmt.Errorf("port %d host %q: %w", entry.Port, entry.HostName, ErrModelRouteNotFound)
	}

	var keys map[string]consumerKey
	if len(authorization) != 0 {
		token, ok := parseBearerToken(authorization)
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
		consumerName, ok := s.authenticateConsumer(candidate.origin.Namespace, authorization, now)
		if !ok {
			return MCPRoute{RouteName: route.RouteName},
				fmt.Errorf("route %q: %w", route.RouteName, ErrConsumerUnauthorized)
		}

		tools, granted := candidate.grants[consumerName]
		if !granted {
			return MCPRoute{RouteName: route.RouteName, ConsumerName: consumerName},
				fmt.Errorf("route %q: %w", route.RouteName, ErrConsumerForbidden)
		}

		route.ConsumerName = consumerName
		route.allowedTools = tools
	}

	return route, nil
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

func (s *Snapshot) authenticateConsumer(namespace string, authorization []string, now time.Time) (string, bool) {
	token, ok := parseBearerToken(authorization)
	if !ok {
		return "", false
	}

	key, found := s.lookupConsumerKey(namespace, sha256.Sum256([]byte(token)), now)

	return key.consumerName, found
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

	item := consumerKey{consumerName: ck.ConsumerName}
	if ck.ExpiresAt != nil {
		item.expiresAt = ck.ExpiresAt.AsTime()
	}

	nsKeys[digest] = item

	return nil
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
	for index, match := range rule.Matches {
		candidate := modelCandidate{
			model:               match.GetExact(),
			all:                 match.GetAll() != nil,
			unavailable:         rule.GetUnavailable() != nil,
			requireConsumerAuth: rule.RequireConsumerAuth,
			origin:              rule.Origin,
			ruleIndex:           rule.RuleIndex,
			matchIndex:          index,
			backend: ModelBackend{
				RouteName: fmt.Sprintf("%s/%s/rule/%d/match/%d", rule.GetOrigin().GetNamespace(), rule.GetOrigin().GetName(), rule.RuleIndex, index),
			},
		}
		if target := rule.GetTarget(); target != nil {
			candidate.backend.Name = target.BindingName
			if target.GetSchema().GetName() == aidataplanev1.APISchemaName_API_SCHEMA_NAME_OPENAI {
				candidate.backend.Schema = aidataplane.APISchema{Name: aidataplane.APISchemaOpenAI, Prefix: target.Schema.Prefix}
			} else {
				candidate.unavailable = true
			}

			candidate.backend.ModelNameOverride = target.ModelNameOverride
			candidate.backend.TargetName = target.TargetName
			auth, ok := resolveAuth(target.AuthenticationRef, target.AuthenticationHeader, target.AuthenticationPrefix, resources)
			if !ok {
				candidate.unavailable = true
			} else {
				candidate.backend.auth = auth
			}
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
			Targets:   make([]MCPTarget, len(route.Targets)),
			byPrefix:  make(map[string]int, len(route.Targets)),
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
