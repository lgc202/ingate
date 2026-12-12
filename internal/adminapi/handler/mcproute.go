package handler

import (
	"context"
	"slices"

	"google.golang.org/protobuf/types/known/timestamppb"

	adminv1 "github.com/lgc202/ingate/api/admin/v1"
	"github.com/lgc202/ingate/internal/adminapi/errno"
	resourcecrud "github.com/lgc202/ingate/internal/adminapi/service/resource"
	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
)

var (
	_ adminv1.MCPRouteServiceServer     = (*MCPRouteHandler)(nil)
	_ adminv1.MCPRouteServiceHTTPServer = (*MCPRouteHandler)(nil)
)

// MCPRouteHandler 实现 MCPRoute 的 gRPC 和 HTTP 协议入口。
type MCPRouteHandler struct {
	adminv1.UnimplementedMCPRouteServiceServer

	service *resourcecrud.CRUD[gatewayv1alpha1.MCPRouteSpec, resourcecrud.MCPRouteListParams]
}

// NewMCPRoute 创建 MCP 路由协议入口，复用注入的业务服务。
func NewMCPRoute(service *resourcecrud.CRUD[gatewayv1alpha1.MCPRouteSpec, resourcecrud.MCPRouteListParams]) *MCPRouteHandler {
	return &MCPRouteHandler{service: service}
}

// CreateMCPRoute 创建 MCPRoute。
func (h *MCPRouteHandler) CreateMCPRoute(
	ctx context.Context,
	req *adminv1.CreateMCPRouteRequest,
) (*adminv1.CreateMCPRouteReply, error) {
	created, err := h.service.Create(ctx, req.GetNamespace(), gatewayv1alpha1.MCPRouteSpec{
		DisplayName:    req.GetDisplayName(),
		ParentRefs:     parentRefsFromProto(req.GetParentRefs()),
		Path:           req.Path,
		BackendRefs:    mcpRouteBackendRefsFromProto(req.GetBackendRefs()),
		Authentication: mcpRouteAuthenticationFromProto(req.GetAuthentication()),
	})
	if err != nil {
		return nil, errno.MCPRoute.From(err)
	}

	return &adminv1.CreateMCPRouteReply{Route: mcpRouteToProto(created)}, nil
}

// GetMCPRoute 读取指定 MCPRoute。
func (h *MCPRouteHandler) GetMCPRoute(
	ctx context.Context,
	req *adminv1.GetMCPRouteRequest,
) (*adminv1.GetMCPRouteReply, error) {
	route, err := h.service.Get(ctx, req.GetNamespace(), req.GetName())
	if err != nil {
		return nil, errno.MCPRoute.From(err)
	}

	return &adminv1.GetMCPRouteReply{Route: mcpRouteToProto(route)}, nil
}

// ListMCPRoutes 分页列出 MCPRoute。
func (h *MCPRouteHandler) ListMCPRoutes(
	ctx context.Context,
	req *adminv1.ListMCPRoutesRequest,
) (*adminv1.ListMCPRoutesReply, error) {
	page, err := h.service.List(ctx, resourcecrud.MCPRouteListParams{
		Namespace:   req.GetNamespace(),
		PageSize:    req.GetPageSize(),
		PageNum:     req.GetPageNum(),
		DisplayName: req.GetDisplayName(),
		GatewayName: req.GetGatewayName(),
		BackendName: req.GetBackendName(),
	})
	if err != nil {
		return nil, errno.MCPRoute.From(err)
	}

	routes := make([]*adminv1.MCPRoute, len(page.Items))
	for i, route := range page.Items {
		routes[i] = mcpRouteToProto(route)
	}

	return &adminv1.ListMCPRoutesReply{Routes: routes, TotalCount: page.TotalCount}, nil
}

// UpdateMCPRoute 完整替换 MCPRoute 的可编辑配置。
func (h *MCPRouteHandler) UpdateMCPRoute(
	ctx context.Context,
	req *adminv1.UpdateMCPRouteRequest,
) (*adminv1.UpdateMCPRouteReply, error) {
	updated, err := h.service.Update(ctx, req.GetNamespace(), req.GetName(), req.GetVersion(), gatewayv1alpha1.MCPRouteSpec{
		DisplayName:    req.GetDisplayName(),
		ParentRefs:     parentRefsFromProto(req.GetParentRefs()),
		Path:           req.Path,
		BackendRefs:    mcpRouteBackendRefsFromProto(req.GetBackendRefs()),
		Authentication: mcpRouteAuthenticationFromProto(req.GetAuthentication()),
	})
	if err != nil {
		return nil, errno.MCPRoute.From(err)
	}

	return &adminv1.UpdateMCPRouteReply{Route: mcpRouteToProto(updated)}, nil
}

// DeleteMCPRoute 删除指定 MCPRoute。
func (h *MCPRouteHandler) DeleteMCPRoute(
	ctx context.Context,
	req *adminv1.DeleteMCPRouteRequest,
) (*adminv1.DeleteMCPRouteReply, error) {
	if err := h.service.Delete(ctx, req.GetNamespace(), req.GetName()); err != nil {
		return nil, errno.MCPRoute.From(err)
	}

	return &adminv1.DeleteMCPRouteReply{}, nil
}

func mcpRouteBackendRefsFromProto(refs []*adminv1.MCPBackendReference) []gatewayv1alpha1.MCPBackendReference {
	result := make([]gatewayv1alpha1.MCPBackendReference, len(refs))
	for i, ref := range refs {
		result[i] = gatewayv1alpha1.MCPBackendReference{
			Name:       ref.GetName(),
			ToolPrefix: ref.GetToolPrefix(),
			Tools:      slices.Clone(ref.GetTools()),
		}
	}

	return result
}

func mcpRouteAuthenticationFromProto(auth *adminv1.MCPRouteAuthentication) *gatewayv1alpha1.MCPRouteAuthentication {
	if auth == nil {
		return nil
	}

	result := &gatewayv1alpha1.MCPRouteAuthentication{Mode: clientAuthModeFromProto(auth.GetMode())}

	for _, grant := range auth.GetGrants() {
		result.Grants = append(result.Grants, gatewayv1alpha1.MCPRouteGrant{
			ConsumerName: grant.GetConsumerName(),
			Tools:        slices.Clone(grant.GetTools()),
		})
	}

	return result
}

func mcpRouteAuthenticationToProto(auth *gatewayv1alpha1.MCPRouteAuthentication) *adminv1.MCPRouteAuthentication {
	if auth == nil {
		return nil
	}

	result := &adminv1.MCPRouteAuthentication{Mode: clientAuthModeToProto(auth.Mode)}

	for _, grant := range auth.Grants {
		result.Grants = append(result.Grants, &adminv1.MCPRouteGrant{
			ConsumerName: grant.ConsumerName,
			Tools:        slices.Clone(grant.Tools),
		})
	}

	return result
}

func mcpRouteToProto(route resourcecrud.Resource[gatewayv1alpha1.MCPRouteSpec]) *adminv1.MCPRoute {
	result := &adminv1.MCPRoute{
		Namespace:      route.Namespace,
		Name:           route.Name,
		DisplayName:    route.Spec.DisplayName,
		Path:           route.Spec.Path,
		CreateTime:     timestamppb.New(route.CreateTime),
		Version:        route.Version,
		Authentication: mcpRouteAuthenticationToProto(route.Spec.Authentication),
	}

	for _, ref := range route.Spec.ParentRefs {
		result.ParentRefs = append(result.ParentRefs, &adminv1.ParentReference{Name: ref.Name, SectionName: ref.SectionName})
	}

	for _, ref := range route.Spec.BackendRefs {
		result.BackendRefs = append(result.BackendRefs, &adminv1.MCPBackendReference{
			Name:       ref.Name,
			ToolPrefix: ref.ToolPrefix,
			Tools:      slices.Clone(ref.Tools),
		})
	}

	return result
}
