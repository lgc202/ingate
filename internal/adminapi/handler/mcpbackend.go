package handler

import (
	"context"
	"errors"

	"google.golang.org/protobuf/types/known/timestamppb"
	"k8s.io/utils/ptr"

	adminv1 "github.com/lgc202/ingate/api/admin/v1"
	"github.com/lgc202/ingate/internal/adminapi/errno"
	"github.com/lgc202/ingate/internal/adminapi/service"
	"github.com/lgc202/ingate/internal/adminapi/types"
	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
)

type mcpBackendHandler struct {
	adminv1.UnimplementedMCPBackendServiceServer
	service *service.MCPBackend
}

func (h *mcpBackendHandler) CreateMCPBackend(
	ctx context.Context,
	req *adminv1.CreateMCPBackendRequest,
) (*adminv1.CreateMCPBackendReply, error) {
	created, err := h.service.Create(ctx, req.GetNamespace(), gatewayv1alpha1.MCPBackendSpec{
		DisplayName:    req.GetDisplayName(),
		BackendRef:     gatewayv1alpha1.BackendReference{Name: req.GetBackendRef().GetName()},
		Path:           req.Path,
		SecurityPolicy: upstreamSecurityPolicyFromProto(req.GetSecurityPolicy()),
	})
	if err != nil {
		return nil, toMCPBackendError(err)
	}

	return &adminv1.CreateMCPBackendReply{
		Backend: mcpBackendToProto(service.UpstreamInfo[gatewayv1alpha1.MCPBackendSpec]{Resource: created}),
	}, nil
}

func (h *mcpBackendHandler) GetMCPBackend(
	ctx context.Context,
	req *adminv1.GetMCPBackendRequest,
) (*adminv1.GetMCPBackendReply, error) {
	backend, err := h.service.Get(ctx, req.GetNamespace(), req.GetName(), req.GetIncludeSummary())
	if err != nil {
		return nil, toMCPBackendError(err)
	}

	return &adminv1.GetMCPBackendReply{Backend: mcpBackendToProto(backend)}, nil
}

func (h *mcpBackendHandler) ListMCPBackends(
	ctx context.Context,
	req *adminv1.ListMCPBackendsRequest,
) (*adminv1.ListMCPBackendsReply, error) {
	page, err := h.service.List(ctx, service.UpstreamListParams{
		ListParams: types.ListParams{
			Namespace:   req.GetNamespace(),
			PageSize:    req.GetPageSize(),
			PageNum:     req.GetPageNum(),
			DisplayName: req.GetDisplayName(),
		},
		IncludeSummary: req.GetIncludeSummary(),
	})
	if err != nil {
		return nil, toMCPBackendError(err)
	}

	backends := make([]*adminv1.MCPBackend, len(page.Items))
	for i, backend := range page.Items {
		backends[i] = mcpBackendToProto(backend)
	}

	return &adminv1.ListMCPBackendsReply{Backends: backends, TotalCount: page.TotalCount}, nil
}

func (h *mcpBackendHandler) UpdateMCPBackend(
	ctx context.Context,
	req *adminv1.UpdateMCPBackendRequest,
) (*adminv1.UpdateMCPBackendReply, error) {
	updated, err := h.service.Update(ctx, req.GetNamespace(), req.GetName(), req.GetVersion(), gatewayv1alpha1.MCPBackendSpec{
		DisplayName:    req.GetDisplayName(),
		BackendRef:     gatewayv1alpha1.BackendReference{Name: req.GetBackendRef().GetName()},
		Path:           req.Path,
		SecurityPolicy: upstreamSecurityPolicyFromProto(req.GetSecurityPolicy()),
	})
	if err != nil {
		return nil, toMCPBackendError(err)
	}

	return &adminv1.UpdateMCPBackendReply{
		Backend: mcpBackendToProto(service.UpstreamInfo[gatewayv1alpha1.MCPBackendSpec]{Resource: updated}),
	}, nil
}

func (h *mcpBackendHandler) DeleteMCPBackend(
	ctx context.Context,
	req *adminv1.DeleteMCPBackendRequest,
) (*adminv1.DeleteMCPBackendReply, error) {
	if err := h.service.Delete(ctx, req.GetNamespace(), req.GetName()); err != nil {
		return nil, toMCPBackendError(err)
	}

	return &adminv1.DeleteMCPBackendReply{}, nil
}

func (h *mcpBackendHandler) DiscoverMCPBackendTools(
	ctx context.Context,
	req *adminv1.DiscoverMCPBackendToolsRequest,
) (*adminv1.DiscoverMCPBackendToolsReply, error) {
	names, err := h.service.DiscoverTools(ctx, req.GetNamespace(), req.GetName())
	if err != nil {
		return nil, toMCPBackendError(err)
	}

	return &adminv1.DiscoverMCPBackendToolsReply{ToolNames: names}, nil
}

func mcpBackendToProto(backend service.UpstreamInfo[gatewayv1alpha1.MCPBackendSpec]) *adminv1.MCPBackend {
	result := &adminv1.MCPBackend{
		Namespace:         backend.Namespace,
		Name:              backend.Name,
		DisplayName:       backend.Spec.DisplayName,
		BackendRef:        &adminv1.BackendReference{Name: backend.Spec.BackendRef.Name},
		Path:              ptr.Deref(backend.Spec.Path, "/mcp"),
		CreateTime:        timestamppb.New(backend.CreateTime),
		Version:           backend.Version,
		SecurityPolicy:    upstreamSecurityPolicyToProto(backend.Spec.SecurityPolicy),
		CredentialSummary: upstreamCredentialSummaryToProto(backend.CredentialSummary),
	}
	if backend.Backend != nil {
		result.Backend = backendToProto(*backend.Backend)
	}

	return result
}

func toMCPBackendError(err error) error {
	switch {
	case errors.Is(err, service.ErrDiscoveryUnavailable):
		return errno.MCPBackendDiscoveryUnavailable.WithCause(err)
	case errors.Is(err, service.ErrDiscoveryCredentialUnavailable):
		return errno.MCPBackendDiscoveryCredentialUnavailable.WithCause(err)
	case errors.Is(err, service.ErrDiscoveryFailed):
		return errno.MCPBackendDiscoveryFailed.WithCause(err)
	default:
		return errno.MCPBackend.From(err)
	}
}
