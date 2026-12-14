package gateway

import (
	"fmt"
	"path"
	"slices"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/emptypb"
	"google.golang.org/protobuf/types/known/timestamppb"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	aidataplanev1 "github.com/lgc202/ingate/api/aidataplane/v1"
	"github.com/lgc202/ingate/internal/controllermanager/dataplane"
	"github.com/lgc202/ingate/internal/pkg/aidataplane"
)

// aiResourceCompilation 将同一份已收敛的入口结果转换为独立 AI Proxy 资源。
// 目标名称复用 Envoy 出口的计算规则，不从路由名称反解析来源或规则位置。
type aiResourceCompilation struct {
	authentications    map[string]*backendAuthentication
	mcpAuthentications map[string]*backendAuthentication
	sources            map[string]aiResourceSource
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

	result := make(map[string]dataplane.AIResource, len(compilation.sources))
	for name, source := range compilation.sources {
		slices.SortFunc(source.refs, compareAIEntryReferences)
		result[name] = source
	}

	return result, nil
}

func newAIResourceCompilation(snapshot publication) (*aiResourceCompilation, error) {
	config := snapshot.ai
	c := &aiResourceCompilation{
		authentications:    snapshot.authentications,
		mcpAuthentications: snapshot.mcpAuthentications,
		sources:            make(map[string]aiResourceSource),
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
	c.sources[name] = aiResourceSource{entry: table.entry}

	models := make(map[string]aidataplane.ModelRoute, len(table.ai.ModelRoutes))
	for _, match := range table.ai.ModelRoutes {
		models[match.Name] = match
	}

	for _, route := range table.models {
		if len(route.grants) > 0 {
			name := "model-authorization/" + route.ResourceName()
			c.sources[name] = aiResourceSource{modelAuthorization: route}
		}

		for i, rule := range route.rules {
			match, ok := models[rule.matches[0].Name]
			if !ok {
				return fmt.Errorf("ModelRoute %q rule %d is missing from entry %q", route.ResourceName(), i, hostName)
			}

			c.addModelRule(route, i, *match.BackendName, table.entry)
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
	backendName string,
	entry *listenerEntry,
) {
	name := fmt.Sprintf("model/%s/rule/%d", route.ResourceName(), index)
	source := c.sources[name]
	source.model = route
	source.ruleIndex = index
	source.modelTarget = c.modelTargets[backendName]
	if source.modelTarget != nil {
		ref := route.rules[index].refs[0]
		authentication := c.authentications[path.Join(route.Namespace, ref.Name)]
		if authentication == nil || authentication.policy.policyInvalid {
			source.modelTarget = nil
		} else if policy := authentication.policy; policy.hasSecurityPolicy {
			source.modelTarget = proto.CloneOf(source.modelTarget)
			source.modelTarget.AuthenticationRef = policy.authRef
			source.modelTarget.AuthenticationHeader = policy.authHeader
			source.modelTarget.AuthenticationPrefix = policy.authPrefix
			c.addAuthentication(authentication)
		}
	}

	source.refs = append(source.refs, aiEntryReference{port: entry.listener.Port, name: entry.ResourceName()})
	c.sources[name] = source
}

func (c *aiResourceCompilation) addMCPRoute(route *mcpRoute, match aidataplane.MCPRoute, entry *listenerEntry) {
	name := "mcp/" + route.ResourceName()
	source := c.sources[name]
	source.mcp = route
	if source.mcpTargets == nil {
		source.mcpTargets = make([]*aidataplanev1.MCPTarget, 0, len(route.refs))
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

			source.mcpTargets = append(source.mcpTargets, target)
		}
	}

	source.refs = append(source.refs, aiEntryReference{port: entry.listener.Port, name: entry.ResourceName()})
	c.sources[name] = source
}

// addAuthentication 以 Secret 身份共用凭据；失效时仍由目标保留认证引用。
func (c *aiResourceCompilation) addAuthentication(auth *backendAuthentication) {
	if auth.secret != nil && auth.secret.valid {
		c.sources[auth.policy.authRef] = aiResourceSource{authentication: auth.secret}
	}
}

func aiResourceOrigin(meta metav1.ObjectMeta) *aidataplanev1.Origin {
	return &aidataplanev1.Origin{
		Namespace:    meta.Namespace,
		Name:         meta.Name,
		CreationTime: timestamppb.New(meta.CreationTimestamp.Time),
	}
}
