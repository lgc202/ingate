package compiler

import (
	"fmt"
	"slices"
	"strings"
	"time"

	cachetypes "github.com/envoyproxy/go-control-plane/pkg/cache/types"
	"google.golang.org/protobuf/types/known/emptypb"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lgc202/ingate/internal/controlplane/resource"
	"github.com/lgc202/ingate/internal/pkg/gateway"
	aidataplanev1 "github.com/lgc202/ingate/internal/pkg/rpc/gen/aidataplane/v1"
)

func compileModelTargets(
	namespace string,
	rule resource.ModelRouteRule,
	aiBackends map[refKey]resource.AIBackend,
	credentials map[refKey]resource.Credential,
	usedUpstreams map[string]compiledUpstream,
	egressTargets map[string]string,
	aiResources map[string]cachetypes.Resource,
) ([]*aidataplanev1.ModelTarget, error) {
	var targets []*aidataplanev1.ModelTarget
	for _, ref := range rule.Targets {
		ab, ok := aiBackends[refKey{namespace: namespace, name: ref.Backend}]
		if !ok {
			continue
		}

		caPEM, err := resolveUpstreamCA(namespace, ab.TLS, credentials)
		if err != nil {
			continue
		}

		authRef, authHeader, authPrefix, authOK := resolveUpstreamAuth(namespace, ab.Auth, credentials, aiResources)
		if !authOK {
			continue
		}

		// 按 AIBackend 身份生成唯一出口目标与 Envoy Cluster，避免按 modelOverride 爆炸复制 RDS 路由。
		targetName, err := aiBackendTargetName(ab.Meta.Namespace, ab.Meta.Name)
		if err != nil {
			return nil, err
		}

		usedUpstreams[targetName] = compiledUpstream{
			clusterName: targetName,
			network:     ab.UpstreamNetwork,
			caPEM:       caPEM,
		}
		egressTargets[targetName] = targetName

		weight := uint32(max(ref.Weight, 1))
		targets = append(targets, &aidataplanev1.ModelTarget{
			BindingName:          ab.Meta.Namespace + "/" + ab.Meta.Name,
			Schema:               buildAPISchemaProto(ab.Provider, ab.BasePath),
			ModelNameOverride:    ref.ModelOverride,
			NetworkBackendName:   targetName,
			TargetName:           targetName,
			AuthenticationRef:    authRef,
			AuthenticationHeader: authHeader,
			AuthenticationPrefix: authPrefix,
			Weight:               weight,
			Priority:             uint32(max(ref.Priority, 0)),
			DirectHost:           directManagedHost(ab.UpstreamNetwork),
		})
	}

	return targets, nil
}

func compileMCPTargets(
	namespace string,
	refs []resource.MCPTarget,
	mcpBackends map[refKey]resource.MCPBackend,
	credentials map[refKey]resource.Credential,
	usedUpstreams map[string]compiledUpstream,
	egressTargets map[string]string,
	aiResources map[string]cachetypes.Resource,
) ([]*aidataplanev1.MCPTarget, error) {
	targets := make([]*aidataplanev1.MCPTarget, 0, len(refs))
	for _, ref := range refs {
		mt := &aidataplanev1.MCPTarget{
			ToolPrefix:   ref.ToolPrefix,
			AllowedTools: slices.Clone(ref.Tools),
		}

		mb, ok := mcpBackends[refKey{namespace: namespace, name: ref.Backend}]
		if !ok {
			mt.Resolution = &aidataplanev1.MCPTarget_Unavailable{Unavailable: &emptypb.Empty{}}
			targets = append(targets, mt)
			continue
		}

		caPEM, err := resolveUpstreamCA(namespace, mb.TLS, credentials)
		if err != nil {
			mt.Resolution = &aidataplanev1.MCPTarget_Unavailable{Unavailable: &emptypb.Empty{}}
			targets = append(targets, mt)
			continue
		}

		authRef, authHeader, authPrefix, authOK := resolveUpstreamAuth(namespace, mb.Auth, credentials, aiResources)
		if !authOK {
			mt.Resolution = &aidataplanev1.MCPTarget_Unavailable{Unavailable: &emptypb.Empty{}}
			targets = append(targets, mt)
			continue
		}

		targetName, err := mcpBackendTargetName(mb.Meta.Namespace, mb.Meta.Name)
		if err != nil {
			return nil, err
		}

		usedUpstreams[targetName] = compiledUpstream{
			clusterName: targetName,
			network:     mb.UpstreamNetwork,
			caPEM:       caPEM,
		}
		egressTargets[targetName] = targetName

		backendPath := mb.Path
		if backendPath == "" {
			backendPath = "/mcp"
		}

		mt.Resolution = &aidataplanev1.MCPTarget_Endpoint{
			Endpoint: &aidataplanev1.MCPTargetEndpoint{
				NetworkBackendName:   targetName,
				BackendPath:          backendPath,
				TargetName:           targetName,
				AuthenticationRef:    authRef,
				AuthenticationHeader: authHeader,
				AuthenticationPrefix: authPrefix,
			},
		}
		targets = append(targets, mt)
	}

	return targets, nil
}

func resolveUpstreamAuth(
	namespace string,
	auth *resource.UpstreamAuth,
	credentials map[refKey]resource.Credential,
	aiResources map[string]cachetypes.Resource,
) (string, string, string, bool) {
	if auth == nil || auth.Credential == "" {
		return "", "", "", true
	}

	cred, ok := credentials[refKey{namespace: namespace, name: auth.Credential}]
	if !ok || cred.Type != resource.CredentialTypeAPIKey || cred.Payload == nil {
		return "", "", "", false
	}

	apiKey := strings.TrimSpace(cred.Payload.APIKey)
	if apiKey == "" {
		return "", "", "", false
	}

	// Authentication 仅写入 aiResources，绝不进入 edgeResources。
	authName := fmt.Sprintf("authentication/%s/%s", namespace, auth.Credential)
	if aiResources != nil {
		aiResources[authName] = &aidataplanev1.Resource{
			Name: authName,
			Payload: &aidataplanev1.Resource_Authentication{
				Authentication: &aidataplanev1.Authentication{ApiKey: apiKey},
			},
		}
	}

	var prefix string
	if auth.Prefix != nil {
		prefix = *auth.Prefix
	}

	return authName, auth.Header, prefix, true
}

func buildOrigin(meta resource.ResourceMeta) *aidataplanev1.Origin {
	created := meta.CreatedAt
	if created.IsZero() {
		created = time.Unix(0, 0).UTC()
	}

	return &aidataplanev1.Origin{
		Namespace:    meta.Namespace,
		Name:         meta.Name,
		CreationTime: timestamppb.New(created),
	}
}

func buildModelMatches(models []string) []*aidataplanev1.ModelMatch {
	if len(models) == 0 {
		return []*aidataplanev1.ModelMatch{{
			Condition: &aidataplanev1.ModelMatch_All{All: &emptypb.Empty{}},
		}}
	}

	out := make([]*aidataplanev1.ModelMatch, 0, len(models))
	for _, model := range models {
		m := strings.TrimSpace(model)
		if m == "" || m == "*" {
			out = append(out, &aidataplanev1.ModelMatch{
				Condition: &aidataplanev1.ModelMatch_All{All: &emptypb.Empty{}},
			})
			continue
		}

		out = append(out, &aidataplanev1.ModelMatch{
			Condition: &aidataplanev1.ModelMatch_Exact{Exact: m},
		})
	}

	return out
}

func buildAPISchemaProto(provider gateway.AIProvider, basePath string) *aidataplanev1.APISchema {
	name := aidataplanev1.APISchemaName_API_SCHEMA_NAME_OPENAI
	if provider == gateway.AIProviderAnthropic {
		name = aidataplanev1.APISchemaName_API_SCHEMA_NAME_ANTHROPIC
	}

	prefix := resource.NormalizeAIBasePath(provider, basePath)

	return &aidataplanev1.APISchema{Name: name, Prefix: prefix}
}

func directManagedHost(net resource.UpstreamNetwork) string {
	if len(net.Endpoints) != 1 || net.TLS == nil {
		return ""
	}

	// 使用自定义 CA 或跳过校验时禁用直连池，确保所有自定义 TLS 校验语义统一走 Envoy egress.sock。
	if net.TLS.CACredential != "" || net.TLS.InsecureSkipVerify {
		return ""
	}

	ep := net.Endpoints[0]
	sni := net.EffectiveSNI()
	if ep.Port != 443 || ep.Address == "" || !strings.EqualFold(ep.Address, sni) {
		return ""
	}

	return strings.ToLower(strings.TrimSpace(ep.Address))
}

func buildModelRouteAuthz(route resource.ModelRoute) *aidataplanev1.ModelRouteAuthorization {
	grants := make([]*aidataplanev1.ModelRouteGrant, 0, len(route.Authentication.Grants))
	for _, g := range route.Authentication.Grants {
		grants = append(grants, &aidataplanev1.ModelRouteGrant{
			ConsumerName: g.Consumer,
			Models:       slices.Clone(g.Models),
		})
	}

	return &aidataplanev1.ModelRouteAuthorization{
		Namespace: route.Meta.Namespace,
		RouteName: route.Meta.Name,
		Grants:    grants,
	}
}

func buildMCPGrants(auth *resource.MCPRouteAuthentication) []*aidataplanev1.MCPRouteGrant {
	if auth == nil || len(auth.Grants) == 0 {
		return nil
	}

	out := make([]*aidataplanev1.MCPRouteGrant, 0, len(auth.Grants))
	for _, g := range auth.Grants {
		out = append(out, &aidataplanev1.MCPRouteGrant{
			ConsumerName: g.Consumer,
			Tools:        slices.Clone(g.Tools),
		})
	}

	return out
}

func buildRateLimitProto(cfg *resource.RateLimitConfig) *aidataplanev1.RateLimitConfig {
	if cfg == nil || len(cfg.Rules) == 0 {
		return nil
	}

	mode := aidataplanev1.RateLimitFailureMode_RATE_LIMIT_FAILURE_MODE_FAIL_OPEN
	if cfg.FailureMode == resource.FailureModeFailClosed {
		mode = aidataplanev1.RateLimitFailureMode_RATE_LIMIT_FAILURE_MODE_FAIL_CLOSED
	}

	rules := make([]*aidataplanev1.RateLimitRule, 0, len(cfg.Rules))
	for _, r := range cfg.Rules {
		metric := aidataplanev1.RateLimitMetric_RATE_LIMIT_METRIC_REQUESTS
		if r.Metric == resource.RateLimitMetricTokens {
			metric = aidataplanev1.RateLimitMetric_RATE_LIMIT_METRIC_TOKENS
		}

		window := aidataplanev1.RateLimitWindow_RATE_LIMIT_WINDOW_MINUTE
		switch r.Window {
		case resource.RateLimitWindowSecond:
			window = aidataplanev1.RateLimitWindow_RATE_LIMIT_WINDOW_SECOND
		case resource.RateLimitWindowDay:
			window = aidataplanev1.RateLimitWindow_RATE_LIMIT_WINDOW_DAY
		}

		rules = append(rules, &aidataplanev1.RateLimitRule{
			Name:   r.Name,
			Metric: metric,
			Window: window,
			Limit:  r.Limit,
		})
	}

	return &aidataplanev1.RateLimitConfig{FailureMode: mode, Rules: rules}
}
