package aiconfig

import (
	"cmp"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"slices"
	"time"

	discoveryv3 "github.com/envoyproxy/go-control-plane/envoy/service/discovery/v3"
	"google.golang.org/protobuf/proto"

	aidataplanev1 "github.com/lgc202/ingate/api/aidataplane/v1"
	"github.com/lgc202/ingate/internal/pkg/aidataplane"
)

// resourceState 保存已接受的资源、入口与认证引用索引；更新先构建候选，不修改旧状态。
// 单个订阅循环拥有写入权，查询只持有独立的不可变 entryConfig。
type resourceState struct {
	resources map[string]versionedResource
	byEntry   map[hostKey]map[string]bool
	// byAuthentication 关联认证资源名与模型规则或 MCP 路由名，缺失的认证也保留使用者索引。
	byAuthentication    map[string]map[string]bool
	views               map[hostKey]*entryConfig
	consumerKeys        *consumerKeyTable
	modelAuthorizations *modelAuthorizationTable
}

type consumerKeyTable struct {
	byNamespace map[string]map[[32]byte]consumerKey
}

type consumerKey struct {
	name         string
	consumerName string
	expiresAt    time.Time
	hasExpiry    bool
}

type modelAuthorizationTable struct {
	byRoute map[modelRouteID]map[string]map[string]bool
}

type modelRouteID struct {
	namespace string
	name      string
}

type versionedResource struct {
	version string
	message *aidataplanev1.Resource
}

type entryConfig struct {
	models []modelCandidate
	mcp    map[string]mcpCandidate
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
	route               MCPRouteView
	origin              *aidataplanev1.Origin
	requireConsumerAuth bool
	grants              []*aidataplanev1.MCPRouteGrant
}

type ruleKey struct {
	namespace string
	name      string
	index     uint32
}

// apply 把一批更新与删除作为一个候选校验；失败时资源、版本及运行索引全部保旧。
// 顶层表浅复制，未变的 protobuf 和入口视图复用；只重建旧、新引用涉及的入口。
func (s *resourceState) apply(response *discoveryv3.DeltaDiscoveryResponse) (*resourceState, error) {
	if response.TypeUrl != aidataplanev1.ResourceType || response.Nonce == "" {
		return nil, errors.New("AI configuration response requires the supported type and a nonce")
	}

	changes, err := s.decodeChanges(response)
	if err != nil {
		return nil, err
	}

	next := &resourceState{
		resources:           make(map[string]versionedResource, len(s.resources)+len(changes)),
		byEntry:             make(map[hostKey]map[string]bool, len(s.byEntry)),
		byAuthentication:    make(map[string]map[string]bool, len(s.byAuthentication)),
		views:               make(map[hostKey]*entryConfig, len(s.views)),
		consumerKeys:        s.consumerKeys,
		modelAuthorizations: s.modelAuthorizations,
	}
	maps.Copy(next.resources, s.resources)
	maps.Copy(next.byEntry, s.byEntry)
	maps.Copy(next.byAuthentication, s.byAuthentication)
	maps.Copy(next.views, s.views)

	affected := make(map[hostKey]bool)
	changedReferences := make(map[string]bool)
	consumerKeysChanged := false
	modelAuthorizationsChanged := false
	for name, resource := range changes {
		previous := s.resources[name]
		if resource.message != nil {
			next.resources[name] = resource
		} else {
			delete(next.resources, name)
		}

		if proto.Equal(previous.message, resource.message) {
			continue
		}

		if previous.message.GetConsumerKey() != nil || resource.message.GetConsumerKey() != nil {
			consumerKeysChanged = true
		}

		if previous.message.GetModelRouteAuthorization() != nil || resource.message.GetModelRouteAuthorization() != nil {
			modelAuthorizationsChanged = true
		}

		oldReferences := resourceAuthenticationRefs(previous.message)
		newReferences := resourceAuthenticationRefs(resource.message)
		for _, reference := range oldReferences {
			if !slices.Contains(newReferences, reference) {
				next.changeAuthentication(reference, name, false, changedReferences)
			}
		}

		for _, reference := range newReferences {
			if !slices.Contains(oldReferences, reference) {
				next.changeAuthentication(reference, name, true, changedReferences)
			}
		}

		for _, key := range resourceEntries(previous.message) {
			next.changeEntry(key, name, false, affected)
		}

		for _, key := range resourceEntries(resource.message) {
			next.changeEntry(key, name, true, affected)
		}
	}

	for reference := range changedReferences {
		if len(next.byAuthentication[reference]) == 0 {
			delete(next.byAuthentication, reference)
		}
	}

	// 所有规则索引更新完后再标记凭据影响范围，避免受 map 遍历顺序影响。
	for name, change := range changes {
		if proto.Equal(change.message, s.resources[name].message) {
			continue
		}

		if change.message.GetAuthentication() == nil && s.resources[name].message.GetAuthentication() == nil {
			continue
		}

		for _, state := range []*resourceState{s, next} {
			for resource := range state.byAuthentication[name] {
				for _, key := range resourceEntries(state.resources[resource].message) {
					affected[key] = true
				}
			}
		}
	}

	for key := range affected {
		view, err := next.buildEntry(key)
		if err != nil {
			return nil, err
		}

		if view == nil {
			delete(next.views, key)
			delete(next.byEntry, key)
		} else {
			next.views[key] = view
		}
	}

	if consumerKeysChanged {
		table, err := next.buildConsumerKeys()
		if err != nil {
			return nil, err
		}

		next.consumerKeys = table
	}

	if modelAuthorizationsChanged {
		table, err := next.buildModelAuthorizations()
		if err != nil {
			return nil, err
		}

		next.modelAuthorizations = table
	}

	return next, nil
}

func (s *resourceState) decodeChanges(response *discoveryv3.DeltaDiscoveryResponse) (map[string]versionedResource, error) {
	changes := make(map[string]versionedResource, len(response.Resources)+len(response.RemovedResources))
	for _, resource := range response.Resources {
		if resource.GetName() == "" || resource.GetVersion() == "" || resource.GetResource() == nil {
			return nil, errors.New("AI configuration update requires a name, version and payload")
		}

		if _, exists := changes[resource.Name]; exists {
			return nil, fmt.Errorf("duplicate AI configuration update %q", resource.Name)
		}

		if resource.Ttl != nil || len(resource.Aliases) != 0 {
			return nil, fmt.Errorf("AI configuration resource %q uses unsupported TTL or aliases", resource.Name)
		}

		message := new(aidataplanev1.Resource)
		if err := resource.Resource.UnmarshalTo(message); err != nil {
			return nil, fmt.Errorf("decode AI configuration resource %q: %w", resource.Name, err)
		}

		if message.Name != resource.Name {
			return nil, fmt.Errorf("AI configuration resource %q has a different payload name", resource.Name)
		}

		if err := validateResource(message); err != nil {
			return nil, fmt.Errorf("validate AI configuration resource %q: %w", resource.Name, err)
		}

		previous := s.resources[resource.Name]
		if proto.Equal(previous.message, message) {
			message = previous.message
		} else if previous.version == resource.Version {
			return nil, fmt.Errorf("AI configuration resource %q changed without a new version", resource.Name)
		}

		changes[resource.Name] = versionedResource{version: resource.Version, message: message}
	}

	for _, name := range response.RemovedResources {
		if _, exists := changes[name]; name == "" || exists {
			return nil, fmt.Errorf("empty or duplicate AI configuration removal %q", name)
		}

		changes[name] = versionedResource{}
	}

	return changes, nil
}

func (s *resourceState) changeEntry(key hostKey, name string, add bool, affected map[hostKey]bool) {
	if !affected[key] {
		s.byEntry[key] = maps.Clone(s.byEntry[key])
		if s.byEntry[key] == nil {
			s.byEntry[key] = make(map[string]bool)
		}

		affected[key] = true
	}

	if add {
		s.byEntry[key][name] = true
	} else {
		delete(s.byEntry[key], name)
	}
}

func (s *resourceState) changeAuthentication(reference, resource string, add bool, changed map[string]bool) {
	if reference == "" {
		return
	}

	if !changed[reference] {
		s.byAuthentication[reference] = maps.Clone(s.byAuthentication[reference])
		if s.byAuthentication[reference] == nil {
			s.byAuthentication[reference] = make(map[string]bool)
		}

		changed[reference] = true
	}

	if add {
		s.byAuthentication[reference][resource] = true
	} else {
		delete(s.byAuthentication[reference], resource)
	}
}

func (s *resourceState) buildEntry(key hostKey) (*entryConfig, error) {
	names := s.byEntry[key]
	if len(names) == 0 {
		return nil, nil
	}

	view := &entryConfig{mcp: make(map[string]mcpCandidate)}
	entries := 0
	models := make(map[ruleKey]bool)
	mcp := make(map[ruleKey]bool)

	for name := range names {
		resource := s.resources[name].message
		switch payload := resource.Payload.(type) {
		case *aidataplanev1.Resource_Entry:
			entries++
		case *aidataplanev1.Resource_ModelRule:
			rule := payload.ModelRule
			identity := ruleKey{namespace: rule.Origin.Namespace, name: rule.Origin.Name, index: rule.RuleIndex}
			if models[identity] {
				return nil, fmt.Errorf("duplicate model rule identity in entry %d/%q", key.port, key.name)
			}

			models[identity] = true
			view.addModelRule(payload.ModelRule, s.resources)
		case *aidataplanev1.Resource_McpRoute:
			route := payload.McpRoute
			identity := ruleKey{namespace: route.Origin.Namespace, name: route.Origin.Name}
			if mcp[identity] {
				return nil, fmt.Errorf("duplicate MCP route identity in entry %d/%q", key.port, key.name)
			}

			mcp[identity] = true
			view.addMCPRoute(payload.McpRoute, s.resources)
		}
	}

	if entries != 1 {
		return nil, fmt.Errorf("AI configuration entry %d/%q requires exactly one Entry, got %d", key.port, key.name, entries)
	}

	slices.SortFunc(view.models, compareModelCandidates)

	return view, nil
}

func (v *entryConfig) addModelRule(rule *aidataplanev1.ModelRule, resources map[string]versionedResource) {
	for index, match := range rule.Matches {
		candidate := modelCandidate{
			model: match.GetExact(), all: match.GetAll() != nil,
			unavailable: rule.GetUnavailable() != nil, requireConsumerAuth: rule.RequireConsumerAuth,
			origin: rule.Origin, ruleIndex: rule.RuleIndex, matchIndex: index,
			backend: ModelBackend{RouteName: fmt.Sprintf("%s/%s/rule/%d/match/%d", rule.Origin.Namespace, rule.Origin.Name, rule.RuleIndex, index)},
		}
		if target := rule.GetTarget(); target != nil {
			candidate.backend.Name = target.BindingName
			candidate.backend.Schema = aidataplane.APISchema{Name: aidataplane.APISchemaOpenAI, Prefix: target.Schema.Prefix}
			candidate.backend.ModelNameOverride = target.ModelNameOverride
			candidate.backend.NetworkBackendName = target.NetworkBackendName
			candidate.backend.TargetName = target.TargetName
			if target.AuthenticationRef != "" {
				authentication := resources[target.AuthenticationRef].message.GetAuthentication()
				if authentication == nil {
					candidate.unavailable = true
				} else {
					candidate.backend.authHeader = target.AuthenticationHeader
					candidate.backend.authPrefix = target.AuthenticationPrefix
					candidate.backend.apiKey = authentication.ApiKey
				}
			}
		}

		v.models = append(v.models, candidate)
	}
}

func (v *entryConfig) addMCPRoute(route *aidataplanev1.MCPRoute, resources map[string]versionedResource) {
	candidate := mcpCandidate{
		origin:              route.Origin,
		requireConsumerAuth: route.GetRequireConsumerAuth(),
		grants:              route.GetGrants(),
		route: MCPRouteView{
			RouteName: route.Origin.Namespace + "/" + route.Origin.Name,
			Targets:   make([]MCPTarget, len(route.Targets)),
			byPrefix:  make(map[string]int, len(route.Targets)),
		},
	}

	for i, target := range route.Targets {
		candidate.route.Targets[i] = resolveMCPTarget(target, resources)
		candidate.route.byPrefix[target.ToolPrefix] = i
	}

	previous, exists := v.mcp[route.Path]
	if !exists || compareOrigins(candidate.origin, previous.origin) < 0 {
		v.mcp[route.Path] = candidate
	}
}

func (s *resourceState) buildConsumerKeys() (*consumerKeyTable, error) {
	var byNamespace map[string]map[[32]byte]consumerKey
	for _, resource := range s.resources {
		key := resource.message.GetConsumerKey()
		if key == nil {
			continue
		}

		var digest [32]byte
		if _, err := hex.Decode(digest[:], []byte(key.KeyHash)); err != nil {
			return nil, fmt.Errorf("decode consumer key %s/%s hash: %w", key.Namespace, key.Name, err)
		}

		if byNamespace == nil {
			byNamespace = make(map[string]map[[32]byte]consumerKey)
		}

		nsKeys := byNamespace[key.Namespace]
		if nsKeys == nil {
			nsKeys = make(map[[32]byte]consumerKey)
			byNamespace[key.Namespace] = nsKeys
		}

		if existing, exists := nsKeys[digest]; exists {
			return nil, fmt.Errorf("duplicate consumer key hash in namespace %q (%q and %q)", key.Namespace, existing.name, key.Name)
		}

		entry := consumerKey{
			name:         key.Name,
			consumerName: key.ConsumerName,
		}

		if key.ExpiresAt != nil {
			entry.expiresAt = key.ExpiresAt.AsTime()
			entry.hasExpiry = true
		}

		nsKeys[digest] = entry
	}

	if len(byNamespace) == 0 {
		return nil, nil
	}

	return &consumerKeyTable{byNamespace: byNamespace}, nil
}

func (s *resourceState) buildModelAuthorizations() (*modelAuthorizationTable, error) {
	byRoute := make(map[modelRouteID]map[string]map[string]bool)
	for _, resource := range s.resources {
		authorization := resource.message.GetModelRouteAuthorization()
		if authorization == nil {
			continue
		}

		route := modelRouteID{namespace: authorization.Namespace, name: authorization.RouteName}
		if _, exists := byRoute[route]; exists {
			return nil, fmt.Errorf("duplicate authorization for model route %s/%s", route.namespace, route.name)
		}

		byConsumer := make(map[string]map[string]bool, len(authorization.Grants))
		for _, grant := range authorization.Grants {
			models := make(map[string]bool, len(grant.Models))
			for _, model := range grant.Models {
				models[model] = true
			}

			byConsumer[grant.ConsumerName] = models
		}

		byRoute[route] = byConsumer
	}

	if len(byRoute) == 0 {
		return nil, nil
	}

	return &modelAuthorizationTable{byRoute: byRoute}, nil
}

func resolveMCPTarget(target *aidataplanev1.MCPTarget, resources map[string]versionedResource) MCPTarget {
	resolved := MCPTarget{ToolPrefix: target.ToolPrefix, allowedTools: target.AllowedTools}
	endpoint := target.GetEndpoint()
	if endpoint == nil {
		resolved.Unavailable = true

		return resolved
	}

	resolved.NetworkBackendName = endpoint.NetworkBackendName
	resolved.BackendPath = endpoint.BackendPath
	resolved.TargetName = endpoint.TargetName
	if endpoint.AuthenticationRef != "" {
		authentication := resources[endpoint.AuthenticationRef].message.GetAuthentication()
		if authentication == nil {
			resolved.Unavailable = true
		} else {
			resolved.authHeader = endpoint.AuthenticationHeader
			resolved.authPrefix = endpoint.AuthenticationPrefix
			resolved.apiKey = authentication.ApiKey
		}
	}

	return resolved
}

func resourceAuthenticationRefs(resource *aidataplanev1.Resource) []string {
	switch payload := resource.GetPayload().(type) {
	case *aidataplanev1.Resource_ModelRule:
		if ref := payload.ModelRule.GetTarget().GetAuthenticationRef(); ref != "" {
			return []string{ref}
		}
	case *aidataplanev1.Resource_McpRoute:
		var refs []string
		for _, target := range payload.McpRoute.Targets {
			ref := target.GetEndpoint().GetAuthenticationRef()
			if ref != "" && !slices.Contains(refs, ref) {
				refs = append(refs, ref)
			}
		}

		return refs
	}

	return nil
}

func resourceEntries(resource *aidataplanev1.Resource) []hostKey {
	var refs []*aidataplanev1.EntryReference
	switch payload := resource.GetPayload().(type) {
	case *aidataplanev1.Resource_Entry:
		return []hostKey{{port: payload.Entry.Port, name: payload.Entry.HostName}}
	case *aidataplanev1.Resource_ModelRule:
		refs = payload.ModelRule.EntryRefs
	case *aidataplanev1.Resource_McpRoute:
		refs = payload.McpRoute.EntryRefs
	}

	keys := make([]hostKey, 0, len(refs))
	for _, ref := range refs {
		keys = append(keys, hostKey{port: ref.Port, name: ref.HostName})
	}

	return keys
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
	if order := a.CreationTime.AsTime().Compare(b.CreationTime.AsTime()); order != 0 {
		return order
	}

	if order := cmp.Compare(a.Namespace, b.Namespace); order != 0 {
		return order
	}

	return cmp.Compare(a.Name, b.Name)
}
