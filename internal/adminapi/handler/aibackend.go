package handler

import (
	"context"
	"errors"

	"google.golang.org/protobuf/types/known/timestamppb"

	adminv1 "github.com/lgc202/ingate/api/admin/v1"
	"github.com/lgc202/ingate/internal/adminapi/errno"
	"github.com/lgc202/ingate/internal/adminapi/service"
	"github.com/lgc202/ingate/internal/adminapi/types"
	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
)

type aiBackendHandler struct {
	adminv1.UnimplementedAIBackendServiceServer
	service *service.AIBackend
}

func (h *aiBackendHandler) CreateAIBackend(
	ctx context.Context,
	req *adminv1.CreateAIBackendRequest,
) (*adminv1.CreateAIBackendReply, error) {
	created, err := h.service.Create(ctx, req.GetNamespace(), gatewayv1alpha1.AIBackendSpec{
		DisplayName:    req.GetDisplayName(),
		BackendRef:     gatewayv1alpha1.BackendReference{Name: req.GetBackendRef().GetName()},
		Schema:         aiBackendSchemaFromProto(req.GetSchema()),
		SecurityPolicy: upstreamSecurityPolicyFromProto(req.GetSecurityPolicy()),
	})
	if err != nil {
		return nil, toAIBackendError(err)
	}

	return &adminv1.CreateAIBackendReply{
		Backend: aiBackendToProto(service.UpstreamInfo[gatewayv1alpha1.AIBackendSpec]{Resource: created}),
	}, nil
}

func (h *aiBackendHandler) GetAIBackend(
	ctx context.Context,
	req *adminv1.GetAIBackendRequest,
) (*adminv1.GetAIBackendReply, error) {
	backend, err := h.service.Get(ctx, req.GetNamespace(), req.GetName(), req.GetIncludeSummary())
	if err != nil {
		return nil, toAIBackendError(err)
	}

	return &adminv1.GetAIBackendReply{Backend: aiBackendToProto(backend)}, nil
}

func (h *aiBackendHandler) ListAIBackends(
	ctx context.Context,
	req *adminv1.ListAIBackendsRequest,
) (*adminv1.ListAIBackendsReply, error) {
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
		return nil, toAIBackendError(err)
	}

	backends := make([]*adminv1.AIBackend, len(page.Items))
	for i, backend := range page.Items {
		backends[i] = aiBackendToProto(backend)
	}

	return &adminv1.ListAIBackendsReply{Backends: backends, TotalCount: page.TotalCount}, nil
}

func (h *aiBackendHandler) UpdateAIBackend(
	ctx context.Context,
	req *adminv1.UpdateAIBackendRequest,
) (*adminv1.UpdateAIBackendReply, error) {
	updated, err := h.service.Update(ctx, req.GetNamespace(), req.GetName(), req.GetVersion(), gatewayv1alpha1.AIBackendSpec{
		DisplayName:    req.GetDisplayName(),
		BackendRef:     gatewayv1alpha1.BackendReference{Name: req.GetBackendRef().GetName()},
		Schema:         aiBackendSchemaFromProto(req.GetSchema()),
		SecurityPolicy: upstreamSecurityPolicyFromProto(req.GetSecurityPolicy()),
	})
	if err != nil {
		return nil, toAIBackendError(err)
	}

	return &adminv1.UpdateAIBackendReply{
		Backend: aiBackendToProto(service.UpstreamInfo[gatewayv1alpha1.AIBackendSpec]{Resource: updated}),
	}, nil
}

func (h *aiBackendHandler) DeleteAIBackend(
	ctx context.Context,
	req *adminv1.DeleteAIBackendRequest,
) (*adminv1.DeleteAIBackendReply, error) {
	if err := h.service.Delete(ctx, req.GetNamespace(), req.GetName()); err != nil {
		return nil, toAIBackendError(err)
	}

	return &adminv1.DeleteAIBackendReply{}, nil
}

func (h *aiBackendHandler) DiscoverAIBackendModels(
	ctx context.Context,
	req *adminv1.DiscoverAIBackendModelsRequest,
) (*adminv1.DiscoverAIBackendModelsReply, error) {
	discovered, err := h.service.DiscoverModels(ctx, req.GetNamespace(), req.GetName())
	if err != nil {
		return nil, toAIBackendError(err)
	}

	models := make([]*adminv1.DiscoveredModel, len(discovered))
	for i, item := range discovered {
		models[i] = &adminv1.DiscoveredModel{Id: item.ID, OwnedBy: item.OwnedBy}
	}

	return &adminv1.DiscoverAIBackendModelsReply{Models: models}, nil
}

func aiBackendSchemaFromProto(schema *adminv1.APISchema) gatewayv1alpha1.APISchema {
	return gatewayv1alpha1.APISchema{
		Name:   gatewayv1alpha1.APISchemaName(schema.GetName()),
		Prefix: schema.GetPrefix(),
	}
}

func aiBackendToProto(backend service.UpstreamInfo[gatewayv1alpha1.AIBackendSpec]) *adminv1.AIBackend {
	result := &adminv1.AIBackend{
		Namespace:         backend.Namespace,
		Name:              backend.Name,
		DisplayName:       backend.Spec.DisplayName,
		BackendRef:        &adminv1.BackendReference{Name: backend.Spec.BackendRef.Name},
		Schema:            &adminv1.APISchema{Name: string(backend.Spec.Schema.Name), Prefix: backend.Spec.Schema.Prefix},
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

func toAIBackendError(err error) error {
	switch {
	case errors.Is(err, service.ErrDiscoveryUnavailable):
		return errno.AIBackendDiscoveryUnavailable.WithCause(err)
	case errors.Is(err, service.ErrDiscoveryAuthFailed):
		return errno.AIBackendDiscoveryAuthFailed.WithCause(err)
	case errors.Is(err, service.ErrDiscoveryFailed):
		return errno.AIBackendDiscoveryFailed.WithCause(err)
	default:
		return errno.AIBackend.From(err)
	}
}
