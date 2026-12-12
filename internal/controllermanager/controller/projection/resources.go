package projection

import (
	"k8s.io/utils/ptr"

	"github.com/lgc202/ingate/internal/pkg/projection/mysql"
	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
)

func gatewayToMySQL(gateway *gatewayv1alpha1.Gateway) mysql.Gateway {
	listeners := make([]mysql.GatewayListener, len(gateway.Spec.Listeners))
	for i, listener := range gateway.Spec.Listeners {
		listeners[i] = mysql.GatewayListener{
			Name:     listener.Name,
			Protocol: string(listener.Protocol),
			Port:     uint16(listener.Port),
			Hostname: listener.Hostname,
		}
		if listener.TLS != nil && len(listener.TLS.CertificateRefs) == 1 {
			listeners[i].CertificateName = listener.TLS.CertificateRefs[0].Name
		}
	}

	return mysql.Gateway{
		Namespace:   gateway.Namespace,
		Name:        gateway.Name,
		DisplayName: gateway.Spec.DisplayName,
		Version:     gateway.ResourceVersion,
		CreatedAt:   gateway.CreationTimestamp.UTC(),
		Listeners:   listeners,
	}
}

func routeToMySQL(route *gatewayv1alpha1.HTTPRoute) mysql.HTTPRoute {
	// 投影使用本轮 Get 或 List 取得的对象副本。
	gatewayv1alpha1.SetDefaultsHTTPRoute(route)

	result := mysql.HTTPRoute{
		Namespace:   route.Namespace,
		Name:        route.Name,
		DisplayName: route.Spec.DisplayName,
		Version:     route.ResourceVersion,
		CreatedAt:   route.CreationTimestamp.UTC(),
		RateLimit:   httpRouteRateLimitToMySQL(route.Spec.RateLimit),
	}

	for _, ref := range route.Spec.ParentRefs {
		result.Parents = append(result.Parents, mysql.HTTPRouteParent{Name: ref.Name, SectionName: ref.SectionName})
	}

	for _, rule := range route.Spec.Rules {
		target := mysql.HTTPRouteRule{Name: rule.Name}
		for _, match := range rule.Matches {
			target.Matches = append(target.Matches, mysql.HTTPRouteMatch{
				PathType:  string(match.Path.Type),
				PathValue: match.Path.Value,
			})
		}

		for _, ref := range rule.BackendRefs {
			target.BackendRefs = append(target.BackendRefs, mysql.HTTPRouteBackendRef{Name: ref.Name})
		}

		result.Rules = append(result.Rules, target)
	}

	return result
}

func httpRouteRateLimitToMySQL(config *gatewayv1alpha1.RouteRateLimitConfig) *mysql.HTTPRouteRateLimit {
	if config == nil {
		return nil
	}

	rules := make([]mysql.HTTPRouteRateLimitRule, len(config.Rules))
	for i, rule := range config.Rules {
		rules[i] = mysql.HTTPRouteRateLimitRule{
			Name: rule.Name, Metric: string(rule.Metric), Window: string(rule.Window), Limit: rule.Limit,
		}
	}

	return &mysql.HTTPRouteRateLimit{FailureMode: string(config.FailureMode), Rules: rules}
}

func backendToMySQL(backend *gatewayv1alpha1.Backend) mysql.Backend {
	var tls *mysql.BackendTLSSettings
	if backend.Spec.TLS != nil {
		tls = &mysql.BackendTLSSettings{
			SNI:                     backend.Spec.TLS.SNI,
			WellKnownCACertificates: backend.Spec.TLS.WellKnownCACertificates,
		}
	}

	endpoints := make([]mysql.BackendEndpoint, len(backend.Spec.Endpoints))
	for i, endpoint := range backend.Spec.Endpoints {
		endpoints[i] = mysql.BackendEndpoint{
			Address: endpoint.Address,
			Port:    uint16(endpoint.Port),
			Weight:  endpoint.Weight,
		}
	}

	return mysql.Backend{
		Namespace:   backend.Namespace,
		Name:        backend.Name,
		DisplayName: backend.Spec.DisplayName,
		Version:     backend.ResourceVersion,
		CreatedAt:   backend.CreationTimestamp.UTC(),
		Endpoints:   endpoints,
		TLS:         tls,
	}
}

func aiBackendToMySQL(backend *gatewayv1alpha1.AIBackend) mysql.AIBackend {
	return mysql.AIBackend{
		Namespace:      backend.Namespace,
		Name:           backend.Name,
		DisplayName:    backend.Spec.DisplayName,
		BackendName:    backend.Spec.BackendRef.Name,
		SchemaName:     string(backend.Spec.Schema.Name),
		SchemaPrefix:   backend.Spec.Schema.Prefix,
		SecurityPolicy: upstreamSecurityPolicyToMySQL(backend.Spec.SecurityPolicy),
		Version:        backend.ResourceVersion,
		CreatedAt:      backend.CreationTimestamp.UTC(),
	}
}

func mcpBackendToMySQL(backend *gatewayv1alpha1.MCPBackend) mysql.MCPBackend {
	return mysql.MCPBackend{
		Namespace:      backend.Namespace,
		Name:           backend.Name,
		DisplayName:    backend.Spec.DisplayName,
		BackendName:    backend.Spec.BackendRef.Name,
		Path:           ptr.Deref(backend.Spec.Path, "/mcp"),
		SecurityPolicy: upstreamSecurityPolicyToMySQL(backend.Spec.SecurityPolicy),
		Version:        backend.ResourceVersion,
		CreatedAt:      backend.CreationTimestamp.UTC(),
	}
}

func modelRouteToMySQL(route *gatewayv1alpha1.ModelRoute) mysql.ModelRoute {
	result := mysql.ModelRoute{
		Namespace:   route.Namespace,
		Name:        route.Name,
		DisplayName: route.Spec.DisplayName,
		Version:     route.ResourceVersion,
		CreatedAt:   route.CreationTimestamp.UTC(),
	}
	if authentication := route.Spec.Authentication; authentication != nil {
		result.Authentication = &mysql.ModelRouteAuthentication{Mode: string(authentication.Mode)}
		for _, grant := range authentication.Grants {
			result.Authentication.Grants = append(result.Authentication.Grants, mysql.ModelRouteGrant{
				ConsumerName: grant.ConsumerName,
				Models:       grant.Models,
			})
		}
	}

	for _, ref := range route.Spec.ParentRefs {
		result.Parents = append(result.Parents, mysql.ModelRouteParent{Name: ref.Name, SectionName: ref.SectionName})
	}

	for _, rule := range route.Spec.Rules {
		target := mysql.ModelRouteRule{Name: rule.Name}
		for _, match := range rule.Matches {
			condition := mysql.ModelRouteMatch{}
			for _, header := range match.Headers {
				condition.Headers = append(condition.Headers, mysql.ModelRouteHeaderMatch{
					Name:  header.Name,
					Type:  string(header.Type),
					Value: header.Value,
				})
			}

			target.Matches = append(target.Matches, condition)
		}

		for _, ref := range rule.BackendRefs {
			target.BackendRefs = append(target.BackendRefs, mysql.ModelRouteBackendRef{
				Name:              ref.Name,
				ModelNameOverride: ref.ModelNameOverride,
			})
		}

		result.Rules = append(result.Rules, target)
	}

	return result
}

// mcpRouteToMySQL 借用只在本次同步期间读取的工具列表。
func mcpRouteToMySQL(route *gatewayv1alpha1.MCPRoute) mysql.MCPRoute {
	result := mysql.MCPRoute{
		Namespace:   route.Namespace,
		Name:        route.Name,
		DisplayName: route.Spec.DisplayName,
		Path:        ptr.Deref(route.Spec.Path, "/mcp"),
		Version:     route.ResourceVersion,
		CreatedAt:   route.CreationTimestamp.UTC(),
	}

	for _, parent := range route.Spec.ParentRefs {
		result.Parents = append(result.Parents, mysql.MCPRouteParent{
			Name:        parent.Name,
			SectionName: parent.SectionName,
		})
	}

	for _, ref := range route.Spec.BackendRefs {
		result.BackendRefs = append(result.BackendRefs, mysql.MCPRouteBackendRef{
			Name:       ref.Name,
			ToolPrefix: ref.ToolPrefix,
			Tools:      ref.Tools,
		})
	}

	if auth := route.Spec.Authentication; auth != nil {
		result.Authentication = &mysql.MCPRouteAuthentication{Mode: string(auth.Mode)}
		for _, grant := range auth.Grants {
			result.Authentication.Grants = append(result.Authentication.Grants, mysql.MCPRouteGrant{
				ConsumerName: grant.ConsumerName,
				Tools:        grant.Tools,
			})
		}
	}

	return result
}

func upstreamSecurityPolicyToMySQL(policy *gatewayv1alpha1.UpstreamSecurityPolicy) *mysql.UpstreamSecurityPolicy {
	if policy == nil {
		return nil
	}

	result := &mysql.UpstreamSecurityPolicy{Type: string(policy.Type)}
	if auth := policy.APIKey; auth != nil {
		result.APIKey = &mysql.UpstreamAPIKeyAuth{
			SecretName: auth.SecretRef.Name,
			Header:     auth.Header,
		}
		if auth.Prefix != nil {
			result.APIKey.Prefix = new(*auth.Prefix)
		}
	}

	return result
}
