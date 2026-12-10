package projection

import (
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/lgc202/ingate/internal/pkg/projection/mysql"
	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
)

// NewModelRoute 创建 ModelRoute 查询模型 Reconciler。
func NewModelRoute(apiClient client.Client, store *mysql.Store) *ProjectionReconciler[*gatewayv1alpha1.ModelRoute, *gatewayv1alpha1.ModelRouteList, mysql.ModelRoute] {
	return newProjectionReconciler(
		apiClient, "modelroute-projection", &gatewayv1alpha1.ModelRoute{}, &gatewayv1alpha1.ModelRouteList{},
		modelRouteToMySQL, store.UpsertModelRoute, store.DeleteModelRoute, store.ListModelRouteKeys,
	)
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
