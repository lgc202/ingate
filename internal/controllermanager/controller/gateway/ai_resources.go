package gateway

import (
	"fmt"
	"path"
	"slices"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/emptypb"
	"google.golang.org/protobuf/types/known/timestamppb"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/lgc202/ingate/internal/controllermanager/dataplane"
	"github.com/lgc202/ingate/internal/pkg/aidataplane"
	aidataplanev1 "github.com/lgc202/ingate/internal/pkg/rpc/gen/aidataplane/v1"
)

// aiResourceCompilation 将同一份已收敛的入口结果转换为独立 AI Proxy 资源。
// 目标名称复用 Envoy 出口的计算规则，不从路由名称反解析来源或规则位置。
type aiResourceCompilation struct {
	authentications    map[string]*backendAuthentication
	mcpAuthentications map[string]*backendAuthentication
	resources          map[string]dataplane.AIResource
	modelRules         map[string]*aiModelRuleResource
	mcpRoutes          map[string]*aiMCPRouteResource
	modelTargets       map[string]*aidataplanev1.ModelTarget
	mcpTargets         map[string]string
}

func (p publication) aiResources() (map[string]dataplane.AIResource, error) {
	if p.aiErr != nil {
		return nil, p.aiErr
	}

	compilation, err := newAIResourceCompilation(p)
	if err != nil {
		return nil, err
	}

	for _, table := range p.tables {
		if table.ai.Name == "" {
			continue
		}

		if err := compilation.addEntry(table); err != nil {
			return nil, err
		}
	}

	result := make(map[string]dataplane.AIResource, len(compilation.resources)+len(compilation.modelRules)+len(compilation.mcpRoutes))
	for name, resource := range compilation.resources {
		result[name] = resource
	}

	for name, rule := range compilation.modelRules {
		slices.SortFunc(rule.refs, compareAIEntryReferences)
		result[name] = *rule
	}

	for name, route := range compilation.mcpRoutes {
		slices.SortFunc(route.refs, compareAIEntryReferences)
		result[name] = *route
	}

	return result, nil
}

func newAIResourceCompilation(snapshot publication) (*aiResourceCompilation, error) {
	config := snapshot.ai
	c := &aiResourceCompilation{
		authentications:    snapshot.authentications,
		mcpAuthentications: snapshot.mcpAuthentications,
		resources:          make(map[string]dataplane.AIResource),
		modelRules:         make(map[string]*aiModelRuleResource),
		mcpRoutes:          make(map[string]*aiMCPRouteResource),
		modelTargets:       make(map[string]*aidataplanev1.ModelTarget, len(config.Backends)),
		mcpTargets:         make(map[string]string, len(config.NetworkBackends)),
	}
	networks := make(map[string]aidataplane.NetworkBackend, len(config.NetworkBackends))
	for _, network := range config.NetworkBackends {
		name, err := aidataplane.MCPTargetName(network)
		if err != nil {
			return nil, err
		}

		networks[network.Name] = network
		c.mcpTargets[network.Name] = name
	}

	for _, backend := range config.Backends {
		name, err := aidataplane.ModelTargetName(backend, networks[backend.NetworkBackendName])
		if err != nil {
			return nil, err
		}

		schemaName, err := protoAPISchemaName(backend.Schema.Name)
		if err != nil {
			return nil, err
		}

		c.modelTargets[backend.Name] = &aidataplanev1.ModelTarget{
			BindingName: backend.Name,
			Schema: &aidataplanev1.APISchema{
				Name:   schemaName,
				Prefix: backend.Schema.Prefix,
			},
			ModelNameOverride:  *backend.ModelNameOverride,
			NetworkBackendName: backend.NetworkBackendName,
			TargetName:         name,
		}
	}

	return c, nil
}

func protoAPISchemaName(name aidataplane.APISchemaName) (aidataplanev1.APISchemaName, error) {
	switch name {
	case aidataplane.APISchemaOpenAI:
		return aidataplanev1.APISchemaName_API_SCHEMA_NAME_OPENAI, nil
	case aidataplane.APISchemaAnthropic:
		return aidataplanev1.APISchemaName_API_SCHEMA_NAME_ANTHROPIC, nil
	default:
		return aidataplanev1.APISchemaName_API_SCHEMA_NAME_UNSPECIFIED, fmt.Errorf("unsupported AI schema %q", name)
	}
}

func (c *aiResourceCompilation) addEntry(table *entryTable) error {
	port, hostName := table.entry.listener.Port, table.ai.Name
	name := fmt.Sprintf("entry/%d/%s", port, hostName)
	c.resources[name] = aiEntryResource{entry: table.entry}

	models := make(map[string]aidataplane.ModelRoute, len(table.ai.ModelRoutes))
	for _, match := range table.ai.ModelRoutes {
		models[match.Name] = match
	}

	for _, route := range table.models {
		if len(route.grants) > 0 {
			name := "model-authorization/" + route.ResourceName()
			c.resources[name] = aiModelAuthResource{route: route}
		}

		for i, rule := range route.rules {
			match, ok := models[rule.matches[0].Name]
			if !ok {
				return fmt.Errorf("ModelRoute %q rule %d is missing from entry %q", route.ResourceName(), i, hostName)
			}

			c.addModelRule(route, i, match.Targets, table.entry)
		}
	}

	for _, match := range table.ai.MCPRoutes {
		c.addMCPRoute(table.mcps[match.Name], match, table.entry)
	}

	return nil
}

func (c *aiResourceCompilation) addModelRule(
	route *modelRoute,
	index int,
	compiledTargets []aidataplane.ModelRouteTarget,
	entry *listenerEntry,
) {
	name := fmt.Sprintf("model/%s/rule/%d", route.ResourceName(), index)
	rule := c.modelRules[name]
	if rule == nil {
		rule = &aiModelRuleResource{route: route, ruleIndex: index}
		c.modelRules[name] = rule
	}

	if rule.targets == nil && len(compiledTargets) > 0 {
		// 按声明顺序解析每个可用引用；部分引用缺失时保留其余健康目标继续服务。
		targetByBinding := make(map[string]aidataplane.ModelRouteTarget, len(compiledTargets))
		for _, target := range compiledTargets {
			targetByBinding[target.BackendName] = target
		}

		targets := make([]*aidataplanev1.ModelTarget, 0, len(compiledTargets))
		for refIndex, ref := range route.rules[index].refs {
			bindingName := fmt.Sprintf("%s/route/%s/rule/%d/ref/%d", path.Join(route.Namespace, ref.Name), route.Name, index, refIndex)
			routeTarget, exists := targetByBinding[bindingName]
			if !exists {
				continue
			}

			base := c.modelTargets[bindingName]
			if base == nil {
				continue
			}

			authentication := c.authentications[path.Join(route.Namespace, ref.Name)]
			if authentication == nil || authentication.policy.policyInvalid {
				continue
			}

			cloned := proto.CloneOf(base)
			cloned.Weight = uint32(routeTarget.Weight)
			cloned.Priority = uint32(routeTarget.Priority)
			if policy := authentication.policy; policy.hasSecurityPolicy {
				cloned.AuthenticationRef = policy.authRef
				cloned.AuthenticationHeader = policy.authHeader
				cloned.AuthenticationPrefix = policy.authPrefix
				c.addAuthentication(authentication)
			}

			targets = append(targets, cloned)
		}

		rule.targets = targets
	}

	rule.refs = append(rule.refs, aiEntryReference{port: entry.listener.Port, name: entry.ResourceName()})
}

func (c *aiResourceCompilation) addMCPRoute(route *mcpRoute, match aidataplane.MCPRoute, entry *listenerEntry) {
	name := "mcp/" + route.ResourceName()
	item := c.mcpRoutes[name]
	if item == nil {
		item = &aiMCPRouteResource{route: route}
		c.mcpRoutes[name] = item
	}

	if item.targets == nil {
		item.targets = make([]*aidataplanev1.MCPTarget, 0, len(route.refs))
		for i, ref := range route.refs {
			target := &aidataplanev1.MCPTarget{
				ToolPrefix:   ref.ToolPrefix,
				AllowedTools: ref.Tools,
				Resolution:   &aidataplanev1.MCPTarget_Unavailable{Unavailable: &emptypb.Empty{}},
			}
			network := match.Targets[i]
			authentication := c.mcpAuthentications[path.Join(route.Namespace, ref.Name)]
			if network.BackendName != "" && authentication != nil && !authentication.policy.policyInvalid {
				policy := authentication.policy
				endpoint := &aidataplanev1.MCPTargetEndpoint{
					NetworkBackendName: network.BackendName,
					BackendPath:        network.BackendPath,
					TargetName:         c.mcpTargets[network.BackendName],
				}
				if policy.hasSecurityPolicy {
					endpoint.AuthenticationRef = policy.authRef
					endpoint.AuthenticationHeader = policy.authHeader
					endpoint.AuthenticationPrefix = policy.authPrefix
					c.addAuthentication(authentication)
				}

				target.Resolution = &aidataplanev1.MCPTarget_Endpoint{Endpoint: endpoint}
			}

			item.targets = append(item.targets, target)
		}
	}

	item.refs = append(item.refs, aiEntryReference{port: entry.listener.Port, name: entry.ResourceName()})
}

// addAuthentication 以 Secret 身份共用凭据；失效时仍由目标保留认证引用。
func (c *aiResourceCompilation) addAuthentication(auth *backendAuthentication) {
	if auth.secret != nil && auth.secret.valid {
		c.resources[auth.policy.authRef] = aiAuthResource{secret: auth.secret}
	}
}

func aiResourceOrigin(meta metav1.ObjectMeta) *aidataplanev1.Origin {
	return &aidataplanev1.Origin{
		Namespace:    meta.Namespace,
		Name:         meta.Name,
		CreationTime: timestamppb.New(meta.CreationTimestamp.Time),
	}
}
