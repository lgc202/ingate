package gateway

import (
	"cmp"
	"slices"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/emptypb"
	"google.golang.org/protobuf/types/known/timestamppb"

	aidataplanev1 "github.com/lgc202/ingate/api/aidataplane/v1"
	"github.com/lgc202/ingate/internal/controllermanager/dataplane"
	"github.com/lgc202/ingate/internal/pkg/aidataplane"
	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
)

// aiResourceSource 只记录生成一个命名资源所需的输入；领域结果来自只读计算图。
// refs 由本次候选独立拥有，不能向上次消息追加入口引用。
type aiResourceSource struct {
	authentication     *credentialSecret
	consumerKey        *compiledConsumerKey
	modelAuthorization *modelRoute
	entry              *listenerEntry
	model              *modelRoute
	ruleIndex          int
	modelTarget        *aidataplanev1.ModelTarget
	mcp                *mcpRoute
	mcpTargets         []*aidataplanev1.MCPTarget
	refs               []aiEntryReference
}

type aiEntryReference struct {
	port int32
	name string
}

// Equal 比较会进入同一个 AI ADS 资源的输入。
func (s aiResourceSource) Equal(other dataplane.AIResource) bool {
	previous, ok := other.(aiResourceSource)
	if !ok || !slices.Equal(s.refs, previous.refs) {
		return false
	}

	if s.authentication != nil {
		return previous.authentication != nil && s.authentication.apiKey == previous.authentication.apiKey
	}

	if s.consumerKey != nil {
		return previous.consumerKey != nil && sameConsumerKey(s.consumerKey, previous.consumerKey)
	}

	if s.modelAuthorization != nil {
		return previous.modelAuthorization != nil &&
			slices.EqualFunc(s.modelAuthorization.grants, previous.modelAuthorization.grants, sameModelRouteGrant)
	}

	if s.entry != nil {
		return previous.entry != nil && s.entry.listener.Port == previous.entry.listener.Port &&
			s.entry.ResourceName() == previous.entry.ResourceName() && s.entry.listener.Hostname == previous.entry.listener.Hostname
	}

	if s.model != nil {
		if previous.model == nil || s.ruleIndex != previous.ruleIndex ||
			compareMeta(s.model.ObjectMeta, previous.model.ObjectMeta) != 0 ||
			s.model.requireConsumerAuth != previous.model.requireConsumerAuth ||
			s.modelTarget.GetTargetName() != previous.modelTarget.GetTargetName() ||
			s.modelTarget.GetAuthenticationRef() != previous.modelTarget.GetAuthenticationRef() ||
			s.modelTarget.GetAuthenticationHeader() != previous.modelTarget.GetAuthenticationHeader() ||
			s.modelTarget.GetAuthenticationPrefix() != previous.modelTarget.GetAuthenticationPrefix() {
			return false
		}

		return slices.EqualFunc(s.model.rules[s.ruleIndex].matches, previous.model.rules[previous.ruleIndex].matches,
			func(a, b aidataplane.ModelRoute) bool { return slices.Equal(a.Headers, b.Headers) })
	}

	if previous.mcp == nil || compareMeta(s.mcp.ObjectMeta, previous.mcp.ObjectMeta) != 0 ||
		s.mcp.match.Path != previous.mcp.match.Path ||
		s.mcp.requireConsumerAuth != previous.mcp.requireConsumerAuth ||
		!slices.EqualFunc(s.mcp.grants, previous.mcp.grants, sameMCPRouteGrant) {
		return false
	}

	return slices.EqualFunc(s.mcpTargets, previous.mcpTargets,
		func(a, b *aidataplanev1.MCPTarget) bool { return proto.Equal(a, b) })
}

// Compile 为一个 IR 键生成 AI Proxy 的资源消息。
func (s aiResourceSource) Compile(name string) (*aidataplanev1.Resource, error) {
	if s.authentication != nil {
		return &aidataplanev1.Resource{
			Name: name,
			Payload: &aidataplanev1.Resource_Authentication{Authentication: &aidataplanev1.Authentication{
				ApiKey: s.authentication.apiKey,
			}},
		}, nil
	}

	if s.consumerKey != nil {
		compiled := &aidataplanev1.ConsumerKey{
			Namespace:    s.consumerKey.key.Namespace,
			Name:         s.consumerKey.key.Name,
			KeyHash:      s.consumerKey.keyHash,
			ConsumerName: s.consumerKey.consumerName,
		}
		if s.consumerKey.expiresAt != nil {
			compiled.ExpiresAt = timestamppb.New(*s.consumerKey.expiresAt)
		}

		return &aidataplanev1.Resource{
			Name:    name,
			Payload: &aidataplanev1.Resource_ConsumerKey{ConsumerKey: compiled},
		}, nil
	}

	if route := s.modelAuthorization; route != nil {
		authorization := &aidataplanev1.ModelRouteAuthorization{Namespace: route.Namespace, RouteName: route.Name}
		for _, grant := range route.grants {
			authorization.Grants = append(authorization.Grants, &aidataplanev1.ModelRouteGrant{
				ConsumerName: grant.ConsumerName,
				Models:       slices.Clone(grant.Models),
			})
		}

		return &aidataplanev1.Resource{
			Name:    name,
			Payload: &aidataplanev1.Resource_ModelRouteAuthorization{ModelRouteAuthorization: authorization},
		}, nil
	}

	if s.entry != nil {
		return &aidataplanev1.Resource{
			Name: name,
			Payload: &aidataplanev1.Resource_Entry{Entry: &aidataplanev1.Entry{
				Port:     s.entry.listener.Port,
				HostName: s.entry.ResourceName(),
				Hostname: s.entry.listener.Hostname,
			}},
		}, nil
	}

	refs := make([]*aidataplanev1.EntryReference, 0, len(s.refs))
	for _, ref := range s.refs {
		refs = append(refs, &aidataplanev1.EntryReference{Port: ref.port, HostName: ref.name})
	}

	if s.model != nil {
		compiled := &aidataplanev1.ModelRule{
			Origin:              aiResourceOrigin(s.model.ObjectMeta),
			RuleIndex:           uint32(s.ruleIndex),
			EntryRefs:           refs,
			Outcome:             &aidataplanev1.ModelRule_Unavailable{Unavailable: &emptypb.Empty{}},
			RequireConsumerAuth: s.model.requireConsumerAuth,
		}
		for _, match := range s.model.rules[s.ruleIndex].matches {
			condition := &aidataplanev1.ModelMatch{Condition: &aidataplanev1.ModelMatch_All{All: &emptypb.Empty{}}}
			if len(match.Headers) != 0 {
				condition.Condition = &aidataplanev1.ModelMatch_Exact{Exact: match.Headers[0].Value}
			}

			compiled.Matches = append(compiled.Matches, condition)
		}

		if s.modelTarget != nil {
			compiled.Outcome = &aidataplanev1.ModelRule_Target{Target: s.modelTarget}
		}

		return &aidataplanev1.Resource{Name: name, Payload: &aidataplanev1.Resource_ModelRule{ModelRule: compiled}}, nil
	}

	compiled := &aidataplanev1.MCPRoute{
		Origin:              aiResourceOrigin(s.mcp.ObjectMeta),
		Path:                s.mcp.match.Path,
		EntryRefs:           refs,
		Targets:             s.mcpTargets,
		RequireConsumerAuth: s.mcp.requireConsumerAuth,
	}
	for _, grant := range s.mcp.grants {
		compiled.Grants = append(compiled.Grants, &aidataplanev1.MCPRouteGrant{
			ConsumerName: grant.ConsumerName,
			Tools:        grant.Tools,
		})
	}

	return &aidataplanev1.Resource{Name: name, Payload: &aidataplanev1.Resource_McpRoute{McpRoute: compiled}}, nil
}

func compareAIEntryReferences(a, b aiEntryReference) int {
	if order := cmp.Compare(a.port, b.port); order != 0 {
		return order
	}

	return cmp.Compare(a.name, b.name)
}

func sameConsumerKey(a, b *compiledConsumerKey) bool {
	if a.key != b.key || a.keyHash != b.keyHash || a.consumerName != b.consumerName {
		return false
	}

	if (a.expiresAt == nil) != (b.expiresAt == nil) {
		return false
	}

	return a.expiresAt == nil || a.expiresAt.Equal(*b.expiresAt)
}

func sameModelRouteGrant(a, b gatewayv1alpha1.ModelRouteGrant) bool {
	return a.ConsumerName == b.ConsumerName && slices.Equal(a.Models, b.Models)
}

func sameMCPRouteGrant(a, b gatewayv1alpha1.MCPRouteGrant) bool {
	return a.ConsumerName == b.ConsumerName && slices.Equal(a.Tools, b.Tools)
}
