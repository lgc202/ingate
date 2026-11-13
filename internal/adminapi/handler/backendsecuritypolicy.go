package handler

import (
	"context"
	"errors"

	"google.golang.org/protobuf/types/known/timestamppb"

	adminv1 "github.com/lgc202/ingate/api/admin/v1"
	"github.com/lgc202/ingate/internal/adminapi/errno"
	"github.com/lgc202/ingate/internal/adminapi/repository"
	backendsecuritypolicyservice "github.com/lgc202/ingate/internal/adminapi/service/backendsecuritypolicy"
	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
)

const defaultBackendSecurityPolicyPageSize = 50

// BackendSecurityPolicyHandler 适配原生认证策略的 HTTP/gRPC 管理协议。
type BackendSecurityPolicyHandler struct {
	adminv1.UnsafeBackendSecurityPolicyServiceServer

	service *backendsecuritypolicyservice.Service
}

var (
	_ adminv1.BackendSecurityPolicyServiceServer     = (*BackendSecurityPolicyHandler)(nil)
	_ adminv1.BackendSecurityPolicyServiceHTTPServer = (*BackendSecurityPolicyHandler)(nil)
)

// NewBackendSecurityPolicy 创建认证策略协议入口。
func NewBackendSecurityPolicy(service *backendsecuritypolicyservice.Service) *BackendSecurityPolicyHandler {
	return &BackendSecurityPolicyHandler{service: service}
}

// CreateBackendSecurityPolicy 保存期望配置，并返回服务端实际保存的策略。
func (h *BackendSecurityPolicyHandler) CreateBackendSecurityPolicy(
	ctx context.Context,
	req *adminv1.CreateBackendSecurityPolicyRequest,
) (*adminv1.CreateBackendSecurityPolicyReply, error) {
	created, err := h.service.Create(ctx, backendsecuritypolicyservice.CreateParams{
		Namespace: req.GetNamespace(),
		Spec:      backendSecurityPolicySpecFromProto(req.GetSpec()),
	})
	if err != nil {
		return nil, toBackendSecurityPolicyError(err)
	}

	return &adminv1.CreateBackendSecurityPolicyReply{Policy: backendSecurityPolicyToProto(created)}, nil
}

// GetBackendSecurityPolicy 读取配置和 Controller 的观测状态。
func (h *BackendSecurityPolicyHandler) GetBackendSecurityPolicy(
	ctx context.Context,
	req *adminv1.GetBackendSecurityPolicyRequest,
) (*adminv1.GetBackendSecurityPolicyReply, error) {
	policy, err := h.service.Get(ctx, req.GetNamespace(), req.GetName())
	if err != nil {
		return nil, toBackendSecurityPolicyError(err)
	}

	return &adminv1.GetBackendSecurityPolicyReply{Policy: backendSecurityPolicyToProto(policy)}, nil
}

// ListBackendSecurityPolicies 在协议边界补齐游标分页默认值。
func (h *BackendSecurityPolicyHandler) ListBackendSecurityPolicies(
	ctx context.Context,
	req *adminv1.ListBackendSecurityPoliciesRequest,
) (*adminv1.ListBackendSecurityPoliciesReply, error) {
	params := backendsecuritypolicyservice.ListParams{
		Namespace: req.GetNamespace(),
		PageSize:  req.GetPageSize(),
		PageToken: req.GetPageToken(),
	}
	if params.PageSize == 0 {
		params.PageSize = defaultBackendSecurityPolicyPageSize
	}

	page, err := h.service.List(ctx, params)
	if err != nil {
		return nil, toBackendSecurityPolicyError(err)
	}

	policies := make([]*adminv1.BackendSecurityPolicy, len(page.Items))
	for i, policy := range page.Items {
		policies[i] = backendSecurityPolicyToProto(policy)
	}

	return &adminv1.ListBackendSecurityPoliciesReply{Policies: policies, NextPageToken: page.NextPageToken}, nil
}

// UpdateBackendSecurityPolicy 按读取版本完整替换 Spec。
func (h *BackendSecurityPolicyHandler) UpdateBackendSecurityPolicy(
	ctx context.Context,
	req *adminv1.UpdateBackendSecurityPolicyRequest,
) (*adminv1.UpdateBackendSecurityPolicyReply, error) {
	updated, err := h.service.Update(ctx, backendsecuritypolicyservice.UpdateParams{
		Namespace: req.GetNamespace(),
		Name:      req.GetName(),
		Version:   req.GetVersion(),
		Spec:      backendSecurityPolicySpecFromProto(req.GetSpec()),
	})
	if err != nil {
		return nil, toBackendSecurityPolicyError(err)
	}

	return &adminv1.UpdateBackendSecurityPolicyReply{Policy: backendSecurityPolicyToProto(updated)}, nil
}

// DeleteBackendSecurityPolicy 显式取消该策略的认证配置。
func (h *BackendSecurityPolicyHandler) DeleteBackendSecurityPolicy(
	ctx context.Context,
	req *adminv1.DeleteBackendSecurityPolicyRequest,
) (*adminv1.DeleteBackendSecurityPolicyReply, error) {
	if err := h.service.Delete(ctx, req.GetNamespace(), req.GetName()); err != nil {
		return nil, toBackendSecurityPolicyError(err)
	}

	return &adminv1.DeleteBackendSecurityPolicyReply{}, nil
}

func backendSecurityPolicySpecFromProto(
	spec *adminv1.BackendSecurityPolicySpec,
) gatewayv1alpha1.BackendSecurityPolicySpec {
	targets := make([]gatewayv1alpha1.LocalPolicyTargetReference, len(spec.GetTargetRefs()))
	for i, target := range spec.GetTargetRefs() {
		targets[i] = gatewayv1alpha1.LocalPolicyTargetReference{
			Group: target.GetGroup(),
			Kind:  target.GetKind(),
			Name:  target.GetName(),
		}
	}

	return gatewayv1alpha1.BackendSecurityPolicySpec{
		TargetRefs: targets,
		Type:       gatewayv1alpha1.BackendSecurityPolicyType(spec.GetType()),
		APIKey: &gatewayv1alpha1.BackendSecurityPolicyAPIKey{
			SecretRef: gatewayv1alpha1.LocalSecretReference{Name: spec.GetApiKey().GetSecretRef().GetName()},
		},
	}
}

func backendSecurityPolicyToProto(
	policy repository.BackendSecurityPolicyInfo,
) *adminv1.BackendSecurityPolicy {
	conditions := make([]*adminv1.BackendSecurityPolicyCondition, len(policy.Conditions))
	for i, condition := range policy.Conditions {
		conditions[i] = &adminv1.BackendSecurityPolicyCondition{
			Type:               condition.Type,
			Status:             string(condition.Status),
			ObservedGeneration: condition.ObservedGeneration,
			LastTransitionTime: timestamppb.New(condition.LastTransitionTime.Time),
			Reason:             condition.Reason,
			Message:            condition.Message,
		}
	}

	return &adminv1.BackendSecurityPolicy{
		Namespace:  policy.Namespace,
		Name:       policy.Name,
		Version:    policy.Version,
		CreateTime: timestamppb.New(policy.CreateTime),
		Generation: policy.Generation,
		Spec:       backendSecurityPolicySpecToProto(policy.Spec),
		Conditions: conditions,
	}
}

func backendSecurityPolicySpecToProto(
	spec gatewayv1alpha1.BackendSecurityPolicySpec,
) *adminv1.BackendSecurityPolicySpec {
	targets := make([]*adminv1.LocalPolicyTargetReference, len(spec.TargetRefs))
	for i, target := range spec.TargetRefs {
		targets[i] = &adminv1.LocalPolicyTargetReference{Group: target.Group, Kind: target.Kind, Name: target.Name}
	}

	result := &adminv1.BackendSecurityPolicySpec{TargetRefs: targets, Type: string(spec.Type)}
	if spec.APIKey != nil {
		result.ApiKey = &adminv1.BackendSecurityPolicyAPIKey{
			SecretRef: &adminv1.LocalSecretReference{Name: spec.APIKey.SecretRef.Name},
		}
	}

	return result
}

func toBackendSecurityPolicyError(err error) error {
	switch {
	case errors.Is(err, backendsecuritypolicyservice.ErrInvalidArgument):
		return errno.ErrBackendSecurityPolicyInvalidArgument.WithCause(err)
	case errors.Is(err, backendsecuritypolicyservice.ErrAlreadyExists):
		return errno.ErrBackendSecurityPolicyAlreadyExists.WithCause(err)
	case errors.Is(err, backendsecuritypolicyservice.ErrNotFound):
		return errno.ErrBackendSecurityPolicyNotFound.WithCause(err)
	case errors.Is(err, backendsecuritypolicyservice.ErrConflict):
		return errno.ErrBackendSecurityPolicyConflict.WithCause(err)
	default:
		return errno.Fallback(err)
	}
}
