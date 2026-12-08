package handler

import (
	"context"
	"errors"

	"google.golang.org/protobuf/types/known/timestamppb"

	adminv1 "github.com/lgc202/ingate/api/admin/v1"
	"github.com/lgc202/ingate/internal/adminapi/errno"
	"github.com/lgc202/ingate/internal/adminapi/repository"
	mcpbackendservice "github.com/lgc202/ingate/internal/adminapi/service/mcpbackend"
	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
)

var (
	_ adminv1.MCPBackendServiceServer     = (*MCPBackendHandler)(nil)
	_ adminv1.MCPBackendServiceHTTPServer = (*MCPBackendHandler)(nil)
)

// MCPBackendHandler 实现 MCPBackend 的 gRPC 和 HTTP 协议入口。
type MCPBackendHandler struct {
	adminv1.UnimplementedMCPBackendServiceServer

	service *mcpbackendservice.Service
}

// NewMCPBackend 创建MCP 服务协议入口，复用注入的业务服务。
func NewMCPBackend(service *mcpbackendservice.Service) *MCPBackendHandler {
	return &MCPBackendHandler{service: service}
}

// CreateMCPBackend 创建 MCPBackend。
func (h *MCPBackendHandler) CreateMCPBackend(
	ctx context.Context,
	req *adminv1.CreateMCPBackendRequest,
) (*adminv1.CreateMCPBackendReply, error) {
	created, err := h.service.Create(ctx, mcpbackendservice.CreateParams{
		Namespace:      req.GetNamespace(),
		DisplayName:    req.GetDisplayName(),
		BackendRef:     gatewayv1alpha1.BackendReference{Name: req.GetBackendRef().GetName()},
		Path:           req.Path,
		SecurityPolicy: upstreamSecurityPolicyFromProto(req.GetSecurityPolicy()),
	})
	if err != nil {
		return nil, toMCPBackendError(err)
	}

	return &adminv1.CreateMCPBackendReply{Backend: mcpBackendToProto(created)}, nil
}

// GetMCPBackend 读取指定 MCPBackend。
func (h *MCPBackendHandler) GetMCPBackend(
	ctx context.Context,
	req *adminv1.GetMCPBackendRequest,
) (*adminv1.GetMCPBackendReply, error) {
	backend, err := h.service.Get(ctx, req.GetNamespace(), req.GetName(), req.GetIncludeSummary())
	if err != nil {
		return nil, toMCPBackendError(err)
	}

	return &adminv1.GetMCPBackendReply{Backend: mcpBackendToProto(backend)}, nil
}

// ListMCPBackends 分页列出 MCPBackend。
func (h *MCPBackendHandler) ListMCPBackends(
	ctx context.Context,
	req *adminv1.ListMCPBackendsRequest,
) (*adminv1.ListMCPBackendsReply, error) {
	page, err := h.service.List(ctx, mcpbackendservice.ListParams{
		Namespace:      req.GetNamespace(),
		PageSize:       req.GetPageSize(),
		PageNum:        req.GetPageNum(),
		DisplayName:    req.GetDisplayName(),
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

// UpdateMCPBackend 完整替换 MCPBackend 的可编辑配置。
func (h *MCPBackendHandler) UpdateMCPBackend(
	ctx context.Context,
	req *adminv1.UpdateMCPBackendRequest,
) (*adminv1.UpdateMCPBackendReply, error) {
	updated, err := h.service.Update(ctx, mcpbackendservice.UpdateParams{
		Namespace:      req.GetNamespace(),
		DisplayName:    req.GetDisplayName(),
		Name:           req.GetName(),
		Version:        req.GetVersion(),
		BackendRef:     gatewayv1alpha1.BackendReference{Name: req.GetBackendRef().GetName()},
		Path:           req.Path,
		SecurityPolicy: upstreamSecurityPolicyFromProto(req.GetSecurityPolicy()),
	})
	if err != nil {
		return nil, toMCPBackendError(err)
	}

	return &adminv1.UpdateMCPBackendReply{Backend: mcpBackendToProto(updated)}, nil
}

// DeleteMCPBackend 删除指定 MCPBackend。
func (h *MCPBackendHandler) DeleteMCPBackend(
	ctx context.Context,
	req *adminv1.DeleteMCPBackendRequest,
) (*adminv1.DeleteMCPBackendReply, error) {
	if err := h.service.Delete(ctx, req.GetNamespace(), req.GetName()); err != nil {
		return nil, toMCPBackendError(err)
	}

	return &adminv1.DeleteMCPBackendReply{}, nil
}

// DiscoverMCPBackendTools 实时探测 MCP 服务的上游工具目录。
func (h *MCPBackendHandler) DiscoverMCPBackendTools(
	ctx context.Context,
	req *adminv1.DiscoverMCPBackendToolsRequest,
) (*adminv1.DiscoverMCPBackendToolsReply, error) {
	names, err := h.service.DiscoverTools(ctx, req.GetNamespace(), req.GetName())
	if err != nil {
		return nil, toMCPBackendError(err)
	}

	return &adminv1.DiscoverMCPBackendToolsReply{ToolNames: names}, nil
}

func mcpBackendToProto(backend repository.MCPBackendInfo) *adminv1.MCPBackend {
	result := &adminv1.MCPBackend{
		Namespace:         backend.Namespace,
		Name:              backend.Name,
		DisplayName:       backend.DisplayName,
		BackendRef:        &adminv1.BackendReference{Name: backend.BackendRef.Name},
		Path:              backend.Path,
		CreateTime:        timestamppb.New(backend.CreateTime),
		Version:           backend.Version,
		SecurityPolicy:    upstreamSecurityPolicyToProto(backend.SecurityPolicy),
		CredentialSummary: upstreamCredentialSummaryToProto(backend.CredentialSummary),
	}
	if backend.Backend != nil {
		result.Backend = backendToProto(*backend.Backend)
	}

	return result
}

func toMCPBackendError(err error) error {
	switch {
	case errors.Is(err, mcpbackendservice.ErrInvalidArgument):
		return errno.ErrMCPBackendInvalidArgument.WithCause(err)
	case errors.Is(err, mcpbackendservice.ErrAlreadyExists):
		return errno.ErrMCPBackendAlreadyExists.WithCause(err)
	case errors.Is(err, mcpbackendservice.ErrNotFound):
		return errno.ErrMCPBackendNotFound.WithCause(err)
	case errors.Is(err, mcpbackendservice.ErrConflict):
		return errno.ErrMCPBackendConflict.WithCause(err)
	case errors.Is(err, mcpbackendservice.ErrDiscoveryUnavailable):
		return errno.ErrMCPBackendDiscoveryUnavailable.WithCause(err)
	case errors.Is(err, mcpbackendservice.ErrDiscoveryCredentialUnavailable):
		return errno.ErrMCPBackendDiscoveryCredentialUnavailable.WithCause(err)
	case errors.Is(err, mcpbackendservice.ErrDiscoveryFailed):
		return errno.ErrMCPBackendDiscoveryFailed.WithCause(err)
	default:
		return errno.Fallback(err)
	}
}
