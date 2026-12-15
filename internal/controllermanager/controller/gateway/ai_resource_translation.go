package gateway

import (
	"cmp"
	"slices"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/emptypb"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lgc202/ingate/internal/controllermanager/dataplane"
	"github.com/lgc202/ingate/internal/pkg/aidataplane"
	aidataplanev1 "github.com/lgc202/ingate/internal/pkg/rpc/gen/aidataplane/v1"
	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
)

type aiEntryReference struct {
	port int32
	name string
}

type aiAuthResource struct {
	secret *credentialSecret
}

type aiConsumerKeyResource struct {
	key *compiledConsumerKey
}

type aiConsumerRateLimitResource struct {
	limit *compiledConsumerRateLimit
}

type aiModelAuthResource struct {
	route *modelRoute
}

type aiEntryResource struct {
	entry *listenerEntry
}

type aiModelRuleResource struct {
	route     *modelRoute
	ruleIndex int
	targets   []*aidataplanev1.ModelTarget
	refs      []aiEntryReference
}

type aiMCPRouteResource struct {
	route   *mcpRoute
	targets []*aidataplanev1.MCPTarget
	refs    []aiEntryReference
}

func (r aiAuthResource) Equal(other dataplane.AIResource) bool {
	prev, ok := other.(aiAuthResource)
	return ok && r.secret.apiKey == prev.secret.apiKey
}

func (r aiAuthResource) Compile(name string) (*aidataplanev1.Resource, error) {
	return &aidataplanev1.Resource{
		Name: name,
		Payload: &aidataplanev1.Resource_Authentication{Authentication: &aidataplanev1.Authentication{
			ApiKey: r.secret.apiKey,
		}},
	}, nil
}

func (r aiConsumerKeyResource) Equal(other dataplane.AIResource) bool {
	prev, ok := other.(aiConsumerKeyResource)
	return ok && sameConsumerKey(r.key, prev.key)
}

func (r aiConsumerKeyResource) Compile(name string) (*aidataplanev1.Resource, error) {
	compiled := &aidataplanev1.ConsumerKey{
		Namespace:    r.key.key.Namespace,
		Name:         r.key.key.Name,
		KeyHash:      r.key.keyHash,
		ConsumerName: r.key.consumerName,
		ConsumerUid:  string(r.key.consumerUID),
	}
	if r.key.expiresAt != nil {
		compiled.ExpiresAt = timestamppb.New(*r.key.expiresAt)
	}

	return &aidataplanev1.Resource{
		Name:    name,
		Payload: &aidataplanev1.Resource_ConsumerKey{ConsumerKey: compiled},
	}, nil
}

func (r aiConsumerRateLimitResource) Equal(other dataplane.AIResource) bool {
	prev, ok := other.(aiConsumerRateLimitResource)
	return ok && sameConsumerRateLimit(r.limit, prev.limit)
}

func (r aiConsumerRateLimitResource) Compile(name string) (*aidataplanev1.Resource, error) {
	compiled := &aidataplanev1.ConsumerRateLimit{
		Namespace:    r.limit.namespace,
		ConsumerName: r.limit.consumerName,
		ConsumerUid:  string(r.limit.consumerUID),
		RateLimit:    compileAIRateLimit(r.limit.rateLimit),
	}

	return &aidataplanev1.Resource{
		Name:    name,
		Payload: &aidataplanev1.Resource_ConsumerRateLimit{ConsumerRateLimit: compiled},
	}, nil
}

func (r aiModelAuthResource) Equal(other dataplane.AIResource) bool {
	prev, ok := other.(aiModelAuthResource)
	return ok && slices.EqualFunc(r.route.grants, prev.route.grants, sameModelRouteGrant)
}

func (r aiModelAuthResource) Compile(name string) (*aidataplanev1.Resource, error) {
	authorization := &aidataplanev1.ModelRouteAuthorization{
		Namespace: r.route.Namespace,
		RouteName: r.route.Name,
		Grants:    make([]*aidataplanev1.ModelRouteGrant, 0, len(r.route.grants)),
	}
	for _, grant := range r.route.grants {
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

func (r aiEntryResource) Equal(other dataplane.AIResource) bool {
	prev, ok := other.(aiEntryResource)
	if !ok {
		return false
	}

	return r.entry.listener.Port == prev.entry.listener.Port &&
		r.entry.ResourceName() == prev.entry.ResourceName() &&
		r.entry.listener.Hostname == prev.entry.listener.Hostname
}

func (r aiEntryResource) Compile(name string) (*aidataplanev1.Resource, error) {
	return &aidataplanev1.Resource{
		Name: name,
		Payload: &aidataplanev1.Resource_Entry{Entry: &aidataplanev1.Entry{
			Port:     r.entry.listener.Port,
			HostName: r.entry.ResourceName(),
			Hostname: r.entry.listener.Hostname,
		}},
	}, nil
}

func (r aiModelRuleResource) Equal(other dataplane.AIResource) bool {
	prev, ok := other.(aiModelRuleResource)
	if !ok || !slices.Equal(r.refs, prev.refs) ||
		r.ruleIndex != prev.ruleIndex ||
		compareMeta(r.route.ObjectMeta, prev.route.ObjectMeta) != 0 ||
		r.route.requireConsumerAuth != prev.route.requireConsumerAuth ||
		!sameRateLimitConfig(r.route.rateLimit, prev.route.rateLimit) ||
		!slices.EqualFunc(r.targets, prev.targets, func(a, b *aidataplanev1.ModelTarget) bool {
			return proto.Equal(a, b)
		}) {
		return false
	}

	return slices.EqualFunc(
		r.route.rules[r.ruleIndex].matches,
		prev.route.rules[prev.ruleIndex].matches,
		func(a, b aidataplane.ModelRoute) bool { return slices.Equal(a.Headers, b.Headers) },
	)
}

func (r aiModelRuleResource) Compile(name string) (*aidataplanev1.Resource, error) {
	compiled := &aidataplanev1.ModelRule{
		Origin:              aiResourceOrigin(r.route.ObjectMeta),
		RuleIndex:           uint32(r.ruleIndex),
		EntryRefs:           compileEntryReferences(r.refs),
		Outcome:             &aidataplanev1.ModelRule_Unavailable{Unavailable: &emptypb.Empty{}},
		RequireConsumerAuth: r.route.requireConsumerAuth,
		RateLimit:           compileAIRateLimit(r.route.rateLimit),
	}
	for _, match := range r.route.rules[r.ruleIndex].matches {
		condition := &aidataplanev1.ModelMatch{Condition: &aidataplanev1.ModelMatch_All{All: &emptypb.Empty{}}}
		if len(match.Headers) != 0 {
			condition.Condition = &aidataplanev1.ModelMatch_Exact{Exact: match.Headers[0].Value}
		}

		compiled.Matches = append(compiled.Matches, condition)
	}

	if len(r.targets) > 0 {
		compiled.Outcome = &aidataplanev1.ModelRule_Targets{
			Targets: &aidataplanev1.ModelTargets{Targets: r.targets},
		}
	}

	return &aidataplanev1.Resource{Name: name, Payload: &aidataplanev1.Resource_ModelRule{ModelRule: compiled}}, nil
}

func (r aiMCPRouteResource) Equal(other dataplane.AIResource) bool {
	prev, ok := other.(aiMCPRouteResource)
	if !ok || !slices.Equal(r.refs, prev.refs) ||
		compareMeta(r.route.ObjectMeta, prev.route.ObjectMeta) != 0 ||
		r.route.match.Path != prev.route.match.Path ||
		r.route.requireConsumerAuth != prev.route.requireConsumerAuth ||
		!sameRateLimitConfig(r.route.rateLimit, prev.route.rateLimit) ||
		!slices.EqualFunc(r.route.grants, prev.route.grants, sameMCPRouteGrant) {
		return false
	}

	return slices.EqualFunc(r.targets, prev.targets, func(a, b *aidataplanev1.MCPTarget) bool {
		return proto.Equal(a, b)
	})
}

func (r aiMCPRouteResource) Compile(name string) (*aidataplanev1.Resource, error) {
	compiled := &aidataplanev1.MCPRoute{
		Origin:              aiResourceOrigin(r.route.ObjectMeta),
		Path:                r.route.match.Path,
		EntryRefs:           compileEntryReferences(r.refs),
		Targets:             r.targets,
		RequireConsumerAuth: r.route.requireConsumerAuth,
		RateLimit:           compileAIRateLimit(r.route.rateLimit),
	}
	for _, grant := range r.route.grants {
		compiled.Grants = append(compiled.Grants, &aidataplanev1.MCPRouteGrant{
			ConsumerName: grant.ConsumerName,
			Tools:        grant.Tools,
		})
	}

	return &aidataplanev1.Resource{Name: name, Payload: &aidataplanev1.Resource_McpRoute{McpRoute: compiled}}, nil
}

func compileEntryReferences(refs []aiEntryReference) []*aidataplanev1.EntryReference {
	out := make([]*aidataplanev1.EntryReference, 0, len(refs))
	for _, ref := range refs {
		out = append(out, &aidataplanev1.EntryReference{Port: ref.port, HostName: ref.name})
	}

	return out
}

func compareAIEntryReferences(a, b aiEntryReference) int {
	if order := cmp.Compare(a.port, b.port); order != 0 {
		return order
	}

	return cmp.Compare(a.name, b.name)
}

func sameConsumerKey(a, b *compiledConsumerKey) bool {
	if a.key != b.key || a.keyHash != b.keyHash || a.consumerName != b.consumerName || a.consumerUID != b.consumerUID {
		return false
	}

	if (a.expiresAt == nil) != (b.expiresAt == nil) {
		return false
	}

	return a.expiresAt == nil || a.expiresAt.Equal(*b.expiresAt)
}

func sameConsumerRateLimit(a, b *compiledConsumerRateLimit) bool {
	return a.namespace == b.namespace &&
		a.consumerName == b.consumerName &&
		a.consumerUID == b.consumerUID &&
		sameRateLimitConfig(a.rateLimit, b.rateLimit)
}

func sameRateLimitConfig(a, b *gatewayv1alpha1.RateLimitConfig) bool {
	if a == nil || b == nil {
		return a == b
	}

	return a.FailureMode == b.FailureMode && slices.Equal(a.Rules, b.Rules)
}

func compileAIRateLimit(config *gatewayv1alpha1.RateLimitConfig) *aidataplanev1.RateLimitConfig {
	if config == nil || len(config.Rules) == 0 {
		return nil
	}

	mode := aidataplanev1.RateLimitFailureMode_RATE_LIMIT_FAILURE_MODE_FAIL_OPEN
	if config.FailureMode == gatewayv1alpha1.RateLimitFailureModeFailClosed {
		mode = aidataplanev1.RateLimitFailureMode_RATE_LIMIT_FAILURE_MODE_FAIL_CLOSED
	}

	rules := make([]*aidataplanev1.RateLimitRule, len(config.Rules))
	for i, rule := range config.Rules {
		metric := aidataplanev1.RateLimitMetric_RATE_LIMIT_METRIC_REQUESTS
		if rule.Metric == gatewayv1alpha1.RateLimitMetricTokens {
			metric = aidataplanev1.RateLimitMetric_RATE_LIMIT_METRIC_TOKENS
		}

		var window aidataplanev1.RateLimitWindow
		switch rule.Window {
		case gatewayv1alpha1.RateLimitWindowSecond:
			window = aidataplanev1.RateLimitWindow_RATE_LIMIT_WINDOW_SECOND
		case gatewayv1alpha1.RateLimitWindowMinute:
			window = aidataplanev1.RateLimitWindow_RATE_LIMIT_WINDOW_MINUTE
		case gatewayv1alpha1.RateLimitWindowDay:
			window = aidataplanev1.RateLimitWindow_RATE_LIMIT_WINDOW_DAY
		}

		rules[i] = &aidataplanev1.RateLimitRule{
			Name:   rule.Name,
			Metric: metric,
			Window: window,
			Limit:  rule.Limit,
		}
	}

	return &aidataplanev1.RateLimitConfig{FailureMode: mode, Rules: rules}
}

func sameModelRouteGrant(a, b gatewayv1alpha1.ModelRouteGrant) bool {
	return a.ConsumerName == b.ConsumerName && slices.Equal(a.Models, b.Models)
}

func sameMCPRouteGrant(a, b gatewayv1alpha1.MCPRouteGrant) bool {
	return a.ConsumerName == b.ConsumerName && slices.Equal(a.Tools, b.Tools)
}
