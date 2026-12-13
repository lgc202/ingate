package handler

import (
	"cmp"
	"context"
	"slices"

	"google.golang.org/protobuf/types/known/timestamppb"

	adminv1 "github.com/lgc202/ingate/api/admin/v1"
	"github.com/lgc202/ingate/internal/adminapi/errno"
	"github.com/lgc202/ingate/internal/adminapi/service"
	"github.com/lgc202/ingate/internal/adminapi/types"
	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
)

type backendHandler struct {
	adminv1.UnimplementedBackendServiceServer
	service *service.CRUD[gatewayv1alpha1.BackendSpec, types.ListParams]
}

func (h *backendHandler) CreateBackend(
	ctx context.Context,
	req *adminv1.CreateBackendRequest,
) (*adminv1.CreateBackendReply, error) {
	created, err := h.service.Create(ctx, req.GetNamespace(), gatewayv1alpha1.BackendSpec{
		DisplayName: req.GetDisplayName(),
		Endpoints:   backendEndpointsFromProto(req.GetEndpoints()),
		TLS:         backendTLSFromProto(req.GetTls()),
	})
	if err != nil {
		return nil, errno.Backend.From(err)
	}

	return &adminv1.CreateBackendReply{Backend: backendToProto(created)}, nil
}

func (h *backendHandler) GetBackend(
	ctx context.Context,
	req *adminv1.GetBackendRequest,
) (*adminv1.GetBackendReply, error) {
	backend, err := h.service.Get(ctx, req.GetNamespace(), req.GetName())
	if err != nil {
		return nil, errno.Backend.From(err)
	}

	return &adminv1.GetBackendReply{Backend: backendToProto(backend)}, nil
}

func (h *backendHandler) ListBackends(
	ctx context.Context,
	req *adminv1.ListBackendsRequest,
) (*adminv1.ListBackendsReply, error) {
	page, err := h.service.List(ctx, types.ListParams{
		Namespace:   req.GetNamespace(),
		PageSize:    req.GetPageSize(),
		PageNum:     req.GetPageNum(),
		DisplayName: req.GetDisplayName(),
	})
	if err != nil {
		return nil, errno.Backend.From(err)
	}

	backends := make([]*adminv1.Backend, len(page.Items))
	for i, backend := range page.Items {
		backends[i] = backendToProto(backend)
	}

	return &adminv1.ListBackendsReply{Backends: backends, TotalCount: page.TotalCount}, nil
}

func (h *backendHandler) UpdateBackend(
	ctx context.Context,
	req *adminv1.UpdateBackendRequest,
) (*adminv1.UpdateBackendReply, error) {
	updated, err := h.service.Update(ctx, req.GetNamespace(), req.GetName(), req.GetVersion(), gatewayv1alpha1.BackendSpec{
		DisplayName: req.GetDisplayName(),
		Endpoints:   backendEndpointsFromProto(req.GetEndpoints()),
		TLS:         backendTLSFromProto(req.GetTls()),
	})
	if err != nil {
		return nil, errno.Backend.From(err)
	}

	return &adminv1.UpdateBackendReply{Backend: backendToProto(updated)}, nil
}

func (h *backendHandler) DeleteBackend(
	ctx context.Context,
	req *adminv1.DeleteBackendRequest,
) (*adminv1.DeleteBackendReply, error) {
	if err := h.service.Delete(ctx, req.GetNamespace(), req.GetName()); err != nil {
		return nil, errno.Backend.From(err)
	}

	return &adminv1.DeleteBackendReply{}, nil
}

func backendEndpointsFromProto(items []*adminv1.Endpoint) []gatewayv1alpha1.Endpoint {
	endpoints := make([]gatewayv1alpha1.Endpoint, len(items))
	for i, endpoint := range items {
		endpoints[i] = gatewayv1alpha1.Endpoint{
			Address: endpoint.GetAddress(),
			Port:    endpoint.GetPort(),
			Weight:  endpoint.GetWeight(),
		}
	}

	return endpoints
}

func backendToProto(backend types.Resource[gatewayv1alpha1.BackendSpec]) *adminv1.Backend {
	endpoints := make([]*adminv1.Endpoint, len(backend.Spec.Endpoints))
	for i, endpoint := range backend.Spec.Endpoints {
		endpoints[i] = &adminv1.Endpoint{
			Address: endpoint.Address,
			Port:    endpoint.Port,
			Weight:  endpoint.Weight,
		}
	}

	// 端点顺序不是业务状态；统一排序，使写入响应与投影查询结果一致。
	slices.SortFunc(endpoints, func(a, b *adminv1.Endpoint) int {
		if order := cmp.Compare(a.Address, b.Address); order != 0 {
			return order
		}

		return cmp.Compare(a.Port, b.Port)
	})

	var tls *adminv1.BackendTLSSettings
	if backend.Spec.TLS != nil {
		tls = &adminv1.BackendTLSSettings{
			Sni:                     backend.Spec.TLS.SNI,
			WellKnownCaCertificates: backend.Spec.TLS.WellKnownCACertificates,
		}
	}

	return &adminv1.Backend{
		Namespace:   backend.Namespace,
		Name:        backend.Name,
		DisplayName: backend.Spec.DisplayName,
		Endpoints:   endpoints,
		Tls:         tls,
		CreateTime:  timestamppb.New(backend.CreateTime),
		Version:     backend.Version,
	}
}

func backendTLSFromProto(tls *adminv1.BackendTLSSettings) *gatewayv1alpha1.BackendTLSSettings {
	if tls == nil {
		return nil
	}

	return &gatewayv1alpha1.BackendTLSSettings{
		SNI:                     tls.Sni,
		WellKnownCACertificates: tls.WellKnownCaCertificates,
	}
}
