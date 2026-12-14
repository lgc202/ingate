package projection

import (
	"k8s.io/utils/ptr"

	dbgen "github.com/lgc202/ingate/internal/pkg/db/postgres/gen"
	"github.com/lgc202/ingate/internal/pkg/db/postgres/jsonb"
	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
)

func gatewayToProjection(gateway *gatewayv1alpha1.Gateway) dbgen.UpsertGatewayParams {
	listeners := make([]jsonb.GatewayListener, len(gateway.Spec.Listeners))
	for i, listener := range gateway.Spec.Listeners {
		listeners[i] = jsonb.GatewayListener{
			Name:     listener.Name,
			Protocol: string(listener.Protocol),
			Port:     uint16(listener.Port),
			Hostname: listener.Hostname,
		}
		if listener.TLS != nil && len(listener.TLS.CertificateRefs) == 1 {
			listeners[i].CertificateName = listener.TLS.CertificateRefs[0].Name
		}
	}

	return dbgen.UpsertGatewayParams{
		Namespace:   gateway.Namespace,
		Name:        gateway.Name,
		DisplayName: gateway.Spec.DisplayName,
		Listeners:   listeners,
		Version:     gateway.ResourceVersion,
		CreatedAt:   gateway.CreationTimestamp.UTC(),
	}
}

func routeToProjection(route *gatewayv1alpha1.HTTPRoute) dbgen.UpsertHTTPRouteParams {
	// 投影使用本轮 Get 或 List 取得的对象副本。
	gatewayv1alpha1.SetDefaultsHTTPRoute(route)

	parents := make([]jsonb.RouteParent, 0, len(route.Spec.ParentRefs))
	for _, ref := range route.Spec.ParentRefs {
		parents = append(parents, jsonb.RouteParent{Name: ref.Name, SectionName: ref.SectionName})
	}

	rules := make([]jsonb.HTTPRouteRule, 0, len(route.Spec.Rules))
	for _, rule := range route.Spec.Rules {
		target := jsonb.HTTPRouteRule{Name: rule.Name}
		for _, match := range rule.Matches {
			target.Matches = append(target.Matches, jsonb.HTTPRouteMatch{
				PathType:  string(match.Path.Type),
				PathValue: match.Path.Value,
			})
		}

		for _, ref := range rule.BackendRefs {
			target.BackendRefs = append(target.BackendRefs, jsonb.HTTPRouteBackendRef{Name: ref.Name})
		}

		rules = append(rules, target)
	}

	return dbgen.UpsertHTTPRouteParams{
		Namespace:   route.Namespace,
		Name:        route.Name,
		DisplayName: route.Spec.DisplayName,
		Parents:     parents,
		Rules:       rules,
		RateLimit:   rateLimitToProjection(route.Spec.RateLimit),
		Version:     route.ResourceVersion,
		CreatedAt:   route.CreationTimestamp.UTC(),
	}
}

func rateLimitToProjection(config *gatewayv1alpha1.RateLimitConfig) *jsonb.RateLimit {
	if config == nil {
		return nil
	}

	failureMode := string(config.FailureMode)
	if failureMode == "" {
		failureMode = string(gatewayv1alpha1.RateLimitFailureModeFailOpen)
	}

	rules := make([]jsonb.RateLimitRule, len(config.Rules))
	for i, rule := range config.Rules {
		rules[i] = jsonb.RateLimitRule{
			Name: rule.Name, Metric: string(rule.Metric), Window: string(rule.Window), Limit: rule.Limit,
		}
	}

	return &jsonb.RateLimit{FailureMode: failureMode, Rules: rules}
}

func backendToProjection(backend *gatewayv1alpha1.Backend) dbgen.UpsertBackendParams {
	var tls *jsonb.BackendTLSSettings
	if backend.Spec.TLS != nil {
		tls = &jsonb.BackendTLSSettings{
			SNI:                     backend.Spec.TLS.SNI,
			WellKnownCACertificates: backend.Spec.TLS.WellKnownCACertificates,
		}
	}

	endpoints := make([]jsonb.BackendEndpoint, len(backend.Spec.Endpoints))
	for i, endpoint := range backend.Spec.Endpoints {
		endpoints[i] = jsonb.BackendEndpoint{
			Address: endpoint.Address,
			Port:    uint16(endpoint.Port),
			Weight:  endpoint.Weight,
		}
	}

	return dbgen.UpsertBackendParams{
		Namespace:   backend.Namespace,
		Name:        backend.Name,
		DisplayName: backend.Spec.DisplayName,
		Endpoints:   endpoints,
		TLS:         tls,
		Version:     backend.ResourceVersion,
		CreatedAt:   backend.CreationTimestamp.UTC(),
	}
}

func aiBackendToProjection(backend *gatewayv1alpha1.AIBackend) dbgen.UpsertAIBackendParams {
	return dbgen.UpsertAIBackendParams{
		Namespace:      backend.Namespace,
		Name:           backend.Name,
		DisplayName:    backend.Spec.DisplayName,
		BackendName:    backend.Spec.BackendRef.Name,
		SchemaName:     string(backend.Spec.Schema.Name),
		SchemaPrefix:   backend.Spec.Schema.Prefix,
		SecurityPolicy: upstreamSecurityPolicyToProjection(backend.Spec.SecurityPolicy),
		Version:        backend.ResourceVersion,
		CreatedAt:      backend.CreationTimestamp.UTC(),
	}
}

func mcpBackendToProjection(backend *gatewayv1alpha1.MCPBackend) dbgen.UpsertMCPBackendParams {
	return dbgen.UpsertMCPBackendParams{
		Namespace:      backend.Namespace,
		Name:           backend.Name,
		DisplayName:    backend.Spec.DisplayName,
		BackendName:    backend.Spec.BackendRef.Name,
		Path:           ptr.Deref(backend.Spec.Path, "/mcp"),
		SecurityPolicy: upstreamSecurityPolicyToProjection(backend.Spec.SecurityPolicy),
		Version:        backend.ResourceVersion,
		CreatedAt:      backend.CreationTimestamp.UTC(),
	}
}

func modelRouteToProjection(route *gatewayv1alpha1.ModelRoute) dbgen.UpsertModelRouteParams {
	parents := make([]jsonb.RouteParent, 0, len(route.Spec.ParentRefs))
	for _, ref := range route.Spec.ParentRefs {
		parents = append(parents, jsonb.RouteParent{Name: ref.Name, SectionName: ref.SectionName})
	}

	rules := make([]jsonb.ModelRouteRule, 0, len(route.Spec.Rules))
	for _, rule := range route.Spec.Rules {
		target := jsonb.ModelRouteRule{Name: rule.Name}
		for _, match := range rule.Matches {
			condition := jsonb.ModelRouteMatch{}
			for _, header := range match.Headers {
				condition.Headers = append(condition.Headers, jsonb.ModelRouteHeaderMatch{
					Name:  header.Name,
					Type:  string(header.Type),
					Value: header.Value,
				})
			}

			target.Matches = append(target.Matches, condition)
		}

		for _, ref := range rule.BackendRefs {
			var weight *int32
			if ref.Weight != nil {
				w := *ref.Weight
				weight = &w
			}

			target.BackendRefs = append(target.BackendRefs, jsonb.ModelRouteBackendRef{
				Name:              ref.Name,
				ModelNameOverride: ref.ModelNameOverride,
				Weight:            weight,
				Priority:          ref.Priority,
			})
		}

		rules = append(rules, target)
	}

	result := dbgen.UpsertModelRouteParams{
		Namespace:   route.Namespace,
		Name:        route.Name,
		DisplayName: route.Spec.DisplayName,
		Parents:     parents,
		Rules:       rules,
		RateLimit:   rateLimitToProjection(route.Spec.RateLimit),
		Version:     route.ResourceVersion,
		CreatedAt:   route.CreationTimestamp.UTC(),
	}
	if authentication := route.Spec.Authentication; authentication != nil {
		result.Authentication = &jsonb.ModelRouteAuthentication{Mode: string(authentication.Mode)}
		for _, grant := range authentication.Grants {
			result.Authentication.Grants = append(result.Authentication.Grants, jsonb.ModelRouteGrant{
				ConsumerName: grant.ConsumerName,
				Models:       grant.Models,
			})
		}
	}

	return result
}

// mcpRouteToProjection 借用只在本次同步期间读取的工具列表。
func mcpRouteToProjection(route *gatewayv1alpha1.MCPRoute) dbgen.UpsertMCPRouteParams {
	parents := make([]jsonb.RouteParent, 0, len(route.Spec.ParentRefs))
	for _, parent := range route.Spec.ParentRefs {
		parents = append(parents, jsonb.RouteParent{
			Name:        parent.Name,
			SectionName: parent.SectionName,
		})
	}

	backendRefs := make([]jsonb.MCPRouteBackendRef, 0, len(route.Spec.BackendRefs))
	for _, ref := range route.Spec.BackendRefs {
		backendRefs = append(backendRefs, jsonb.MCPRouteBackendRef{
			Name:       ref.Name,
			ToolPrefix: ref.ToolPrefix,
			Tools:      ref.Tools,
		})
	}

	result := dbgen.UpsertMCPRouteParams{
		Namespace:   route.Namespace,
		Name:        route.Name,
		DisplayName: route.Spec.DisplayName,
		Parents:     parents,
		Path:        ptr.Deref(route.Spec.Path, "/mcp"),
		BackendRefs: backendRefs,
		RateLimit:   rateLimitToProjection(route.Spec.RateLimit),
		Version:     route.ResourceVersion,
		CreatedAt:   route.CreationTimestamp.UTC(),
	}
	if auth := route.Spec.Authentication; auth != nil {
		result.Authentication = &jsonb.MCPRouteAuthentication{Mode: string(auth.Mode)}
		for _, grant := range auth.Grants {
			result.Authentication.Grants = append(result.Authentication.Grants, jsonb.MCPRouteGrant{
				ConsumerName: grant.ConsumerName,
				Tools:        grant.Tools,
			})
		}
	}

	return result
}

func upstreamSecurityPolicyToProjection(policy *gatewayv1alpha1.UpstreamSecurityPolicy) *jsonb.UpstreamSecurityPolicy {
	if policy == nil {
		return nil
	}

	result := &jsonb.UpstreamSecurityPolicy{Type: string(policy.Type)}
	if auth := policy.APIKey; auth != nil {
		result.APIKey = &jsonb.UpstreamAPIKeyAuth{
			SecretName: auth.SecretRef.Name,
			Header:     auth.Header,
		}
		if auth.Prefix != nil {
			result.APIKey.Prefix = new(*auth.Prefix)
		}
	}

	return result
}
