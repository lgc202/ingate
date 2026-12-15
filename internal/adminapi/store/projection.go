package store

import (
	"slices"

	"k8s.io/utils/ptr"

	"github.com/lgc202/ingate/internal/adminapi/types"
	dbgen "github.com/lgc202/ingate/internal/pkg/db/postgres/gen"
	"github.com/lgc202/ingate/internal/pkg/db/postgres/jsonb"
	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
)

func gatewayFromDB(gateway dbgen.Gateway) types.Resource[gatewayv1alpha1.GatewaySpec] {
	listeners := make([]gatewayv1alpha1.Listener, len(gateway.Listeners))
	for i, listener := range gateway.Listeners {
		listeners[i] = gatewayv1alpha1.Listener{
			Name:     listener.Name,
			Protocol: gatewayv1alpha1.Protocol(listener.Protocol),
			Port:     int32(listener.Port),
			Hostname: listener.Hostname,
		}
		if listener.CertificateName != "" {
			listeners[i].TLS = &gatewayv1alpha1.ListenerTLSConfig{
				CertificateRefs: []gatewayv1alpha1.SecretObjectReference{{Name: listener.CertificateName}},
			}
		}
	}

	return types.Resource[gatewayv1alpha1.GatewaySpec]{
		Namespace:  gateway.Namespace,
		Name:       gateway.Name,
		Version:    gateway.Version,
		CreateTime: gateway.CreatedAt,
		Spec:       gatewayv1alpha1.GatewaySpec{DisplayName: gateway.DisplayName, Listeners: listeners},
	}
}

func backendFromDB(backend dbgen.Backend) types.Resource[gatewayv1alpha1.BackendSpec] {
	var tls *gatewayv1alpha1.BackendTLSSettings
	if backend.TLS != nil {
		tls = &gatewayv1alpha1.BackendTLSSettings{
			SNI:                     backend.TLS.SNI,
			WellKnownCACertificates: backend.TLS.WellKnownCACertificates,
		}
	}

	endpoints := make([]gatewayv1alpha1.Endpoint, len(backend.Endpoints))
	for i, endpoint := range backend.Endpoints {
		endpoints[i] = gatewayv1alpha1.Endpoint{
			Address: endpoint.Address,
			Port:    int32(endpoint.Port),
			Weight:  endpoint.Weight,
		}
	}

	return types.Resource[gatewayv1alpha1.BackendSpec]{
		Namespace:  backend.Namespace,
		Name:       backend.Name,
		Version:    backend.Version,
		CreateTime: backend.CreatedAt,
		Spec:       gatewayv1alpha1.BackendSpec{DisplayName: backend.DisplayName, Endpoints: endpoints, TLS: tls},
	}
}

func httpRouteFromDB(route dbgen.HTTPRoute) types.Resource[gatewayv1alpha1.HTTPRouteSpec] {
	result := types.Resource[gatewayv1alpha1.HTTPRouteSpec]{
		Namespace:  route.Namespace,
		Name:       route.Name,
		CreateTime: route.CreatedAt,
		Version:    route.Version,
	}
	result.Spec.DisplayName = route.DisplayName
	result.Spec.ParentRefs = parentRefsFromDB(route.Parents)
	result.Spec.RateLimit = rateLimitFromDB(route.RateLimit)

	for _, rule := range route.Rules {
		target := gatewayv1alpha1.HTTPRouteRule{Name: rule.Name}
		for _, match := range rule.Matches {
			target.Matches = append(target.Matches, gatewayv1alpha1.HTTPRouteMatch{
				Path: &gatewayv1alpha1.PathMatch{
					Type:  gatewayv1alpha1.PathMatchType(match.PathType),
					Value: match.PathValue,
				},
			})
		}

		for _, ref := range rule.BackendRefs {
			target.BackendRefs = append(target.BackendRefs, gatewayv1alpha1.BackendReference{Name: ref.Name})
		}

		result.Spec.Rules = append(result.Spec.Rules, target)
	}

	return result
}

func aiBackendFromDB(backend dbgen.AIBackend) types.Resource[gatewayv1alpha1.AIBackendSpec] {
	return types.Resource[gatewayv1alpha1.AIBackendSpec]{
		Namespace:  backend.Namespace,
		Name:       backend.Name,
		Version:    backend.Version,
		CreateTime: backend.CreatedAt,
		Spec: gatewayv1alpha1.AIBackendSpec{
			DisplayName: backend.DisplayName,
			BackendRef:  gatewayv1alpha1.BackendReference{Name: backend.BackendName},
			Schema: gatewayv1alpha1.APISchema{
				Name:   gatewayv1alpha1.APISchemaName(backend.SchemaName),
				Prefix: backend.SchemaPrefix,
			},
			SecurityPolicy: upstreamSecurityPolicyFromDB(backend.SecurityPolicy),
		},
	}
}

func modelRouteFromDB(route dbgen.ModelRoute) types.Resource[gatewayv1alpha1.ModelRouteSpec] {
	result := types.Resource[gatewayv1alpha1.ModelRouteSpec]{
		Namespace:  route.Namespace,
		Name:       route.Name,
		Version:    route.Version,
		CreateTime: route.CreatedAt,
	}
	result.Spec.DisplayName = route.DisplayName
	result.Spec.ParentRefs = parentRefsFromDB(route.Parents)
	result.Spec.RateLimit = rateLimitFromDB(route.RateLimit)

	if auth := route.Authentication; auth != nil {
		result.Spec.Authentication = &gatewayv1alpha1.ModelRouteAuthentication{
			Mode: gatewayv1alpha1.ClientAuthMode(auth.Mode),
		}
		for _, grant := range auth.Grants {
			result.Spec.Authentication.Grants = append(result.Spec.Authentication.Grants, gatewayv1alpha1.ModelRouteGrant{
				ConsumerName: grant.ConsumerName,
				Models:       grant.Models,
			})
		}
	}

	for _, rule := range route.Rules {
		target := gatewayv1alpha1.ModelRouteRule{Name: rule.Name}
		for _, match := range rule.Matches {
			condition := gatewayv1alpha1.ModelRouteMatch{}
			for _, header := range match.Headers {
				condition.Headers = append(condition.Headers, gatewayv1alpha1.HTTPHeaderMatch{
					Name:  header.Name,
					Type:  gatewayv1alpha1.HeaderMatchType(header.Type),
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

			target.BackendRefs = append(target.BackendRefs, gatewayv1alpha1.AIBackendReference{
				Name:              ref.Name,
				ModelNameOverride: ref.ModelNameOverride,
				Weight:            weight,
				Priority:          ref.Priority,
			})
		}

		result.Spec.Rules = append(result.Spec.Rules, target)
	}

	return result
}

func mcpBackendFromDB(backend dbgen.MCPBackend) types.Resource[gatewayv1alpha1.MCPBackendSpec] {
	return types.Resource[gatewayv1alpha1.MCPBackendSpec]{
		Namespace:  backend.Namespace,
		Name:       backend.Name,
		Version:    backend.Version,
		CreateTime: backend.CreatedAt,
		Spec: gatewayv1alpha1.MCPBackendSpec{
			DisplayName:    backend.DisplayName,
			BackendRef:     gatewayv1alpha1.BackendReference{Name: backend.BackendName},
			Path:           ptr.To(backend.Path),
			SecurityPolicy: upstreamSecurityPolicyFromDB(backend.SecurityPolicy),
		},
	}
}

func mcpRouteFromDB(route dbgen.MCPRoute) types.Resource[gatewayv1alpha1.MCPRouteSpec] {
	result := types.Resource[gatewayv1alpha1.MCPRouteSpec]{
		Namespace:  route.Namespace,
		Name:       route.Name,
		Version:    route.Version,
		CreateTime: route.CreatedAt,
	}
	result.Spec.DisplayName = route.DisplayName
	result.Spec.Path = ptr.To(route.Path)
	result.Spec.ParentRefs = parentRefsFromDB(route.Parents)
	result.Spec.RateLimit = rateLimitFromDB(route.RateLimit)

	for _, ref := range route.BackendRefs {
		result.Spec.BackendRefs = append(result.Spec.BackendRefs, gatewayv1alpha1.MCPBackendReference{
			Name:       ref.Name,
			ToolPrefix: ref.ToolPrefix,
			Tools:      slices.Clone(ref.Tools),
		})
	}

	if auth := route.Authentication; auth != nil {
		result.Spec.Authentication = &gatewayv1alpha1.MCPRouteAuthentication{Mode: gatewayv1alpha1.ClientAuthMode(auth.Mode)}
		for _, grant := range auth.Grants {
			result.Spec.Authentication.Grants = append(result.Spec.Authentication.Grants, gatewayv1alpha1.MCPRouteGrant{
				ConsumerName: grant.ConsumerName,
				Tools:        slices.Clone(grant.Tools),
			})
		}
	}

	return result
}

func parentRefsFromDB(refs []jsonb.RouteParent) []gatewayv1alpha1.ParentReference {
	if len(refs) == 0 {
		return nil
	}

	result := make([]gatewayv1alpha1.ParentReference, len(refs))
	for i, ref := range refs {
		result[i] = gatewayv1alpha1.ParentReference{
			Name:        ref.Name,
			SectionName: ref.SectionName,
		}
	}

	return result
}

func rateLimitFromDB(config *jsonb.RateLimit) *gatewayv1alpha1.RateLimitConfig {
	if config == nil {
		return nil
	}

	rules := make([]gatewayv1alpha1.RateLimitRule, len(config.Rules))
	for i, rule := range config.Rules {
		rules[i] = gatewayv1alpha1.RateLimitRule{
			Name:   rule.Name,
			Metric: gatewayv1alpha1.RateLimitMetric(rule.Metric),
			Window: gatewayv1alpha1.RateLimitWindow(rule.Window),
			Limit:  rule.Limit,
		}
	}

	return &gatewayv1alpha1.RateLimitConfig{
		FailureMode: gatewayv1alpha1.RateLimitFailureMode(config.FailureMode),
		Rules:       rules,
	}
}

func upstreamSecurityPolicyFromDB(policy *jsonb.UpstreamSecurityPolicy) *gatewayv1alpha1.UpstreamSecurityPolicy {
	if policy == nil {
		return nil
	}

	result := &gatewayv1alpha1.UpstreamSecurityPolicy{Type: gatewayv1alpha1.UpstreamSecurityPolicyType(policy.Type)}
	if auth := policy.APIKey; auth != nil {
		result.APIKey = &gatewayv1alpha1.UpstreamAPIKeyAuth{
			SecretRef: gatewayv1alpha1.LocalSecretReference{Name: auth.SecretName},
			Header:    auth.Header,
		}
		if auth.Prefix != nil {
			result.APIKey.Prefix = new(*auth.Prefix)
		}
	}

	return result
}
