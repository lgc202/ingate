package gateway

import (
	"context"
	"fmt"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"

	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
)

// backendStatus 保存某一代服务的引用裁决，供回写前核对对象身份。
type backendStatus struct {
	key       client.ObjectKey
	uid       types.UID
	condition metav1.Condition
}

func (r *Reconciler) reconcileBackendStatuses(ctx context.Context, snapshot publication) error {
	for _, status := range snapshot.modelStatuses {
		var backend gatewayv1alpha1.AIBackend
		if err := r.updateBackendStatus(ctx, status, &backend, &backend.Status.Conditions); err != nil {
			return fmt.Errorf("reconcile AIBackend status: %w", err)
		}
	}

	for _, status := range snapshot.mcpStatuses {
		var backend gatewayv1alpha1.MCPBackend
		if err := r.updateBackendStatus(ctx, status, &backend, &backend.Status.Conditions); err != nil {
			return fmt.Errorf("reconcile MCPBackend status: %w", err)
		}
	}

	return nil
}

func (r *Reconciler) updateBackendStatus(
	ctx context.Context,
	status backendStatus,
	backend client.Object,
	conditions *[]metav1.Condition,
) error {
	if err := r.client.Get(ctx, status.key, backend); err != nil {
		if apierrors.IsNotFound(err) {
			return nil
		}

		return fmt.Errorf("get backend %q for status: %w", status.key, err)
	}

	// 同名重建、新声明或正在删除的对象不能由旧裁决确认。
	if backend.GetUID() != status.uid || backend.GetGeneration() != status.condition.ObservedGeneration ||
		!backend.GetDeletionTimestamp().IsZero() {
		return nil
	}

	if !meta.SetStatusCondition(conditions, status.condition) {
		return nil
	}

	if err := r.client.Status().Update(ctx, backend); err != nil {
		return fmt.Errorf("update backend %q status: %w", status.key, err)
	}

	return nil
}

func resolvedBackendRefs(generation int64, network *networkBackend, auth *backendAuthentication) metav1.Condition {
	condition := metav1.Condition{
		Type:               "ResolvedRefs",
		Status:             metav1.ConditionFalse,
		ObservedGeneration: generation,
	}
	switch {
	case auth.policy.policyInvalid:
		condition.Reason = "InvalidSecurityPolicy"
		condition.Message = "upstream security policy is invalid"
	case auth.policy.hasSecurityPolicy && auth.secret == nil:
		condition.Reason = "SecretNotFound"
		condition.Message = "upstream credential Secret does not exist"
	case auth.policy.hasSecurityPolicy && !auth.secret.valid:
		condition.Reason = "InvalidSecret"
		condition.Message = "upstream credential Secret must be active and Opaque with a valid data.apiKey"
	case network == nil:
		condition.Reason = "BackendNotFound"
		condition.Message = "network Backend does not exist or is being deleted"
	default:
		condition.Status = metav1.ConditionTrue
		condition.Reason = "ResolvedRefs"
		condition.Message = "backend references resolve to usable resources"
	}

	return condition
}
