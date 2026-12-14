package handler

import (
	"context"
	"slices"

	"google.golang.org/protobuf/types/known/timestamppb"

	adminv1 "github.com/lgc202/ingate/api/admin/v1"
	"github.com/lgc202/ingate/internal/adminapi/errno"
	"github.com/lgc202/ingate/internal/adminapi/service"
	"github.com/lgc202/ingate/internal/adminapi/types"
	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
)

type modelRouteHandler struct {
	adminv1.UnimplementedModelRouteServiceServer
	service *service.CRUD[gatewayv1alpha1.ModelRouteSpec, types.RouteListParams]
}

func (h *modelRouteHandler) CreateModelRoute(
	ctx context.Context,
	req *adminv1.CreateModelRouteRequest,
) (*adminv1.CreateModelRouteReply, error) {
	created, err := h.service.Create(ctx, req.GetNamespace(), gatewayv1alpha1.ModelRouteSpec{
		DisplayName:    req.GetDisplayName(),
		Authentication: modelRouteAuthenticationFromProto(req.GetAuthentication()),
		ParentRefs:     parentRefsFromProto(req.GetParentRefs()),
		Rules:          modelRouteRulesFromProto(req.GetRules()),
		RateLimit:      rateLimitFromProto(req.GetRateLimit()),
	})
	if err != nil {
		return nil, errno.ModelRoute.From(err)
	}

	return &adminv1.CreateModelRouteReply{Route: modelRouteToProto(created)}, nil
}

func (h *modelRouteHandler) GetModelRoute(
	ctx context.Context,
	req *adminv1.GetModelRouteRequest,
) (*adminv1.GetModelRouteReply, error) {
	route, err := h.service.Get(ctx, req.GetNamespace(), req.GetName())
	if err != nil {
		return nil, errno.ModelRoute.From(err)
	}

	return &adminv1.GetModelRouteReply{Route: modelRouteToProto(route)}, nil
}

func (h *modelRouteHandler) ListModelRoutes(
	ctx context.Context,
	req *adminv1.ListModelRoutesRequest,
) (*adminv1.ListModelRoutesReply, error) {
	page, err := h.service.List(ctx, types.RouteListParams{
		Namespace:   req.GetNamespace(),
		PageSize:    req.GetPageSize(),
		PageNum:     req.GetPageNum(),
		DisplayName: req.GetDisplayName(),
		GatewayName: req.GetGatewayName(),
		BackendName: req.GetBackendName(),
	})
	if err != nil {
		return nil, errno.ModelRoute.From(err)
	}

	routes := make([]*adminv1.ModelRoute, len(page.Items))
	for i, route := range page.Items {
		routes[i] = modelRouteToProto(route)
	}

	return &adminv1.ListModelRoutesReply{Routes: routes, TotalCount: page.TotalCount}, nil
}

func (h *modelRouteHandler) UpdateModelRoute(
	ctx context.Context,
	req *adminv1.UpdateModelRouteRequest,
) (*adminv1.UpdateModelRouteReply, error) {
	updated, err := h.service.Update(ctx, req.GetNamespace(), req.GetName(), req.GetVersion(), gatewayv1alpha1.ModelRouteSpec{
		DisplayName:    req.GetDisplayName(),
		Authentication: modelRouteAuthenticationFromProto(req.GetAuthentication()),
		ParentRefs:     parentRefsFromProto(req.GetParentRefs()),
		Rules:          modelRouteRulesFromProto(req.GetRules()),
		RateLimit:      rateLimitFromProto(req.GetRateLimit()),
	})
	if err != nil {
		return nil, errno.ModelRoute.From(err)
	}

	return &adminv1.UpdateModelRouteReply{Route: modelRouteToProto(updated)}, nil
}

func (h *modelRouteHandler) DeleteModelRoute(
	ctx context.Context,
	req *adminv1.DeleteModelRouteRequest,
) (*adminv1.DeleteModelRouteReply, error) {
	if err := h.service.Delete(ctx, req.GetNamespace(), req.GetName()); err != nil {
		return nil, errno.ModelRoute.From(err)
	}

	return &adminv1.DeleteModelRouteReply{}, nil
}

func modelRouteAuthenticationFromProto(auth *adminv1.ModelRouteAuthentication) *gatewayv1alpha1.ModelRouteAuthentication {
	if auth == nil {
		return nil
	}

	result := &gatewayv1alpha1.ModelRouteAuthentication{Mode: clientAuthModeFromProto(auth.GetMode())}
	for _, grant := range auth.GetGrants() {
		result.Grants = append(result.Grants, gatewayv1alpha1.ModelRouteGrant{
			ConsumerName: grant.GetConsumerName(),
			Models:       slices.Clone(grant.GetModels()),
		})
	}

	return result
}

func modelRouteAuthenticationToProto(auth *gatewayv1alpha1.ModelRouteAuthentication) *adminv1.ModelRouteAuthentication {
	if auth == nil {
		return nil
	}

	result := &adminv1.ModelRouteAuthentication{Mode: clientAuthModeToProto(auth.Mode)}
	for _, grant := range auth.Grants {
		result.Grants = append(result.Grants, &adminv1.ModelRouteGrant{
			ConsumerName: grant.ConsumerName,
			Models:       slices.Clone(grant.Models),
		})
	}

	return result
}

func modelRouteRulesFromProto(rules []*adminv1.ModelRouteRule) []gatewayv1alpha1.ModelRouteRule {
	result := make([]gatewayv1alpha1.ModelRouteRule, len(rules))
	for i, rule := range rules {
		target := &result[i]
		target.Name = rule.GetName()
		for _, match := range rule.GetMatches() {
			condition := gatewayv1alpha1.ModelRouteMatch{}
			for _, header := range match.GetHeaders() {
				condition.Headers = append(condition.Headers, gatewayv1alpha1.HTTPHeaderMatch{
					Name:  header.GetName(),
					Type:  gatewayv1alpha1.HeaderMatchType(header.GetType()),
					Value: header.GetValue(),
				})
			}

			target.Matches = append(target.Matches, condition)
		}

		for _, ref := range rule.GetBackendRefs() {
			var weight *int32
			if ref.Weight != nil {
				w := ref.GetWeight()
				weight = &w
			}

			target.BackendRefs = append(target.BackendRefs, gatewayv1alpha1.AIBackendReference{
				Name:              ref.GetName(),
				ModelNameOverride: ref.GetModelNameOverride(),
				Weight:            weight,
				Priority:          ref.GetPriority(),
			})
		}
	}

	return result
}

func modelRouteToProto(route types.Resource[gatewayv1alpha1.ModelRouteSpec]) *adminv1.ModelRoute {
	result := &adminv1.ModelRoute{
		Namespace:      route.Namespace,
		Name:           route.Name,
		DisplayName:    route.Spec.DisplayName,
		Authentication: modelRouteAuthenticationToProto(route.Spec.Authentication),
		RateLimit:      rateLimitToProto(route.Spec.RateLimit),
		CreateTime:     timestamppb.New(route.CreateTime),
		Version:        route.Version,
	}

	for _, ref := range route.Spec.ParentRefs {
		result.ParentRefs = append(result.ParentRefs, &adminv1.ParentReference{Name: ref.Name, SectionName: ref.SectionName})
	}

	for _, rule := range route.Spec.Rules {
		target := &adminv1.ModelRouteRule{Name: rule.Name}
		for _, match := range rule.Matches {
			condition := &adminv1.ModelRouteMatch{}
			for _, header := range match.Headers {
				condition.Headers = append(condition.Headers, &adminv1.HTTPHeaderMatch{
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

			target.BackendRefs = append(target.BackendRefs, &adminv1.AIBackendReference{
				Name:              ref.Name,
				ModelNameOverride: ref.ModelNameOverride,
				Weight:            weight,
				Priority:          ref.Priority,
			})
		}

		result.Rules = append(result.Rules, target)
	}

	return result
}
