package aiconfig

import (
	"cmp"
	"fmt"
	"slices"

	aidataplanev1 "github.com/lgc202/ingate/api/aidataplane/v1"
	"github.com/lgc202/ingate/internal/pkg/aidataplane"
)

type entryConfig struct {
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
	route               MCPRouteView
	origin              *aidataplanev1.Origin
	requireConsumerAuth bool
	grants              map[string]map[string]struct{}
}

type ruleKey struct {
	namespace string
	name      string
	index     uint32
}

func (s *resourceState) buildEntry(key hostKey) (*entryConfig, error) {
	names := s.byEntry[key]
	if len(names) == 0 {
		return nil, nil
	}

	view := &entryConfig{
		mcp:             make(map[string]mcpCandidate),
		modelNamespaces: make(map[string]struct{}),
	}
	var candidates []modelCandidate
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
			identity := ruleKey{namespace: rule.GetOrigin().GetNamespace(), name: rule.GetOrigin().GetName(), index: rule.RuleIndex}
			if models[identity] {
				return nil, &resourceRejection{name: name, kind: "duplicate_model_rule"}
			}

			models[identity] = true
			view.modelNamespaces[rule.GetOrigin().GetNamespace()] = struct{}{}
			candidates = appendModelCandidates(candidates, rule, s.resources)
		case *aidataplanev1.Resource_McpRoute:
			route := payload.McpRoute
			identity := ruleKey{namespace: route.GetOrigin().GetNamespace(), name: route.GetOrigin().GetName()}
			if mcp[identity] {
				return nil, &resourceRejection{name: name, kind: "duplicate_mcp_route"}
			}

			mcp[identity] = true
			view.addMCPRoute(payload.McpRoute, s.resources)
		}
	}

	if entries != 1 {
		return nil, &resourceRejection{name: key.name, kind: "entry_cardinality"}
	}

	slices.SortFunc(candidates, compareModelCandidates)
	view.exactModels = make(map[string]modelCandidate)
	for _, candidate := range candidates {
		if candidate.all {
			view.fallbackModel = &candidate
			break
		}

		if _, exists := view.exactModels[candidate.model]; !exists {
			view.exactModels[candidate.model] = candidate
		}
	}

	return view, nil
}

func (v *entryConfig) addMCPRoute(route *aidataplanev1.MCPRoute, resources map[string]versionedResource) {
	candidate := mcpCandidate{
		origin:              route.Origin,
		requireConsumerAuth: route.GetRequireConsumerAuth(),
		grants:              make(map[string]map[string]struct{}, len(route.Grants)),
		route: MCPRouteView{
			RouteName: route.GetOrigin().GetNamespace() + "/" + route.GetOrigin().GetName(),
			Targets:   make([]MCPTarget, len(route.Targets)),
			byPrefix:  make(map[string]int, len(route.Targets)),
		},
	}

	for _, grant := range route.Grants {
		candidate.grants[grant.ConsumerName] = toolSet(grant.Tools)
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

func appendModelCandidates(candidates []modelCandidate, rule *aidataplanev1.ModelRule, resources map[string]versionedResource) []modelCandidate {
	for index, match := range rule.Matches {
		candidate := modelCandidate{
			model: match.GetExact(), all: match.GetAll() != nil,
			unavailable: rule.GetUnavailable() != nil, requireConsumerAuth: rule.RequireConsumerAuth,
			origin: rule.Origin, ruleIndex: rule.RuleIndex, matchIndex: index,
			backend: ModelBackend{RouteName: fmt.Sprintf("%s/%s/rule/%d/match/%d", rule.GetOrigin().GetNamespace(), rule.GetOrigin().GetName(), rule.RuleIndex, index)},
		}
		if target := rule.GetTarget(); target != nil {
			candidate.backend.Name = target.BindingName
			switch target.GetSchema().GetName() {
			case aidataplanev1.APISchemaName_API_SCHEMA_NAME_OPENAI:
				candidate.backend.Schema = aidataplane.APISchema{Name: aidataplane.APISchemaOpenAI, Prefix: target.Schema.Prefix}
			default:
				candidate.unavailable = true
			}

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

		candidates = append(candidates, candidate)
	}

	return candidates
}

func resolveMCPTarget(target *aidataplanev1.MCPTarget, resources map[string]versionedResource) MCPTarget {
	resolved := MCPTarget{ToolPrefix: target.ToolPrefix, allowedTools: toolSet(target.AllowedTools)}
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
	if order := a.GetCreationTime().AsTime().Compare(b.GetCreationTime().AsTime()); order != 0 {
		return order
	}

	if order := cmp.Compare(a.GetNamespace(), b.GetNamespace()); order != 0 {
		return order
	}

	return cmp.Compare(a.GetName(), b.GetName())
}
