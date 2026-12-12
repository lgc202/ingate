package handler

import (
	"context"
	"errors"

	"google.golang.org/protobuf/types/known/timestamppb"

	adminv1 "github.com/lgc202/ingate/api/admin/v1"
	"github.com/lgc202/ingate/internal/adminapi/errno"
	aibackendservice "github.com/lgc202/ingate/internal/adminapi/service/aibackend"
	resourcecrud "github.com/lgc202/ingate/internal/adminapi/service/resource"
	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
)

var (
	_ adminv1.AIBackendServiceServer     = (*AIBackendHandler)(nil)
	_ adminv1.AIBackendServiceHTTPServer = (*AIBackendHandler)(nil)
)

// AIBackendHandler 实现 AIBackend 的 gRPC 和 HTTP 协议入口。
type AIBackendHandler struct {
	adminv1.UnimplementedAIBackendServiceServer

	service *aibackendservice.Service
}

// NewAIBackend 创建模型服务协议入口，复用注入的业务服务。
func NewAIBackend(service *aibackendservice.Service) *AIBackendHandler {
	return &AIBackendHandler{service: service}
}

// CreateAIBackend 创建 AIBackend。
func (h *AIBackendHandler) CreateAIBackend(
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

	return &adminv1.CreateAIBackendReply{Backend: aiBackendToProto(aibackendservice.Info{Resource: created})}, nil
}

// GetAIBackend 读取指定 AIBackend。
func (h *AIBackendHandler) GetAIBackend(
	ctx context.Context,
	req *adminv1.GetAIBackendRequest,
) (*adminv1.GetAIBackendReply, error) {
	backend, err := h.service.Get(ctx, req.GetNamespace(), req.GetName(), req.GetIncludeSummary())
	if err != nil {
		return nil, toAIBackendError(err)
	}

	return &adminv1.GetAIBackendReply{Backend: aiBackendToProto(backend)}, nil
}

// ListAIBackends 分页列出 AIBackend。
func (h *AIBackendHandler) ListAIBackends(
	ctx context.Context,
	req *adminv1.ListAIBackendsRequest,
) (*adminv1.ListAIBackendsReply, error) {
	page, err := h.service.List(ctx, aibackendservice.ListParams{
		ListParams: resourcecrud.ListParams{
			Namespace: req.GetNamespace(), PageSize: req.GetPageSize(), PageNum: req.GetPageNum(), DisplayName: req.GetDisplayName(),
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

// UpdateAIBackend 完整替换 AIBackend 的可编辑配置。
func (h *AIBackendHandler) UpdateAIBackend(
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

	return &adminv1.UpdateAIBackendReply{Backend: aiBackendToProto(aibackendservice.Info{Resource: updated})}, nil
}

// DeleteAIBackend 删除指定 AIBackend。
func (h *AIBackendHandler) DeleteAIBackend(
	ctx context.Context,
	req *adminv1.DeleteAIBackendRequest,
) (*adminv1.DeleteAIBackendReply, error) {
	if err := h.service.Delete(ctx, req.GetNamespace(), req.GetName()); err != nil {
		return nil, toAIBackendError(err)
	}

	return &adminv1.DeleteAIBackendReply{}, nil
}

// DiscoverAIBackendModels 实时探测模型服务上游 OpenAI /models 列表。
func (h *AIBackendHandler) DiscoverAIBackendModels(
	ctx context.Context,
	req *adminv1.DiscoverAIBackendModelsRequest,
) (*adminv1.DiscoverAIBackendModelsReply, error) {
	discovered, err := h.service.DiscoverModels(ctx, req.GetNamespace(), req.GetName())
	if err != nil {
		return nil, toAIBackendError(err)
	}

	models := make([]*adminv1.DiscoveredModel, len(discovered))
	for i, item := range discovered {
		models[i] = &adminv1.DiscoveredModel{
			Id:      item.ID,
			OwnedBy: item.OwnedBy,
		}
	}

	return &adminv1.DiscoverAIBackendModelsReply{Models: models}, nil
}

func aiBackendSchemaFromProto(schema *adminv1.APISchema) gatewayv1alpha1.APISchema {
	return gatewayv1alpha1.APISchema{
		Name:   gatewayv1alpha1.APISchemaName(schema.GetName()),
		Prefix: schema.GetPrefix(),
	}
}

func aiBackendToProto(backend aibackendservice.Info) *adminv1.AIBackend {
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
	case errors.Is(err, aibackendservice.ErrDiscoveryUnavailable):
		return errno.ErrAIBackendDiscoveryUnavailable.WithCause(err)
	case errors.Is(err, aibackendservice.ErrDiscoveryAuthFailed):
		return errno.ErrAIBackendDiscoveryAuthFailed.WithCause(err)
	case errors.Is(err, aibackendservice.ErrDiscoveryFailed):
		return errno.ErrAIBackendDiscoveryFailed.WithCause(err)
	default:
		return errno.AIBackend.From(err)
	}
}
