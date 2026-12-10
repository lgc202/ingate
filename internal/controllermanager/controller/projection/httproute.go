package projection

import (
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/lgc202/ingate/internal/pkg/projection/mysql"
	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
)

// NewHTTPRoute 创建 HTTPRoute 查询模型 Reconciler。
func NewHTTPRoute(apiClient client.Client, store *mysql.Store) *ProjectionReconciler[*gatewayv1alpha1.HTTPRoute, *gatewayv1alpha1.HTTPRouteList, mysql.HTTPRoute] {
	return newProjectionReconciler(
		apiClient, "httproute-projection", &gatewayv1alpha1.HTTPRoute{}, &gatewayv1alpha1.HTTPRouteList{},
		routeToMySQL, store.UpsertHTTPRoute, store.DeleteHTTPRoute, store.ListHTTPRouteKeys,
	)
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
