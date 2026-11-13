package gateway

import (
	"context"
	"fmt"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	"sigs.k8s.io/controller-runtime/pkg/client"

	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
)

func (r *Reconciler) reconcileSecurityPolicies(ctx context.Context) error {
	for _, status := range r.sources.policyStatuses.List() {
		compiled := status.policy
		if !compiled.DeletionTimestamp.IsZero() {
			continue
		}

		key := client.ObjectKeyFromObject(compiled)
		var policy gatewayv1alpha1.BackendSecurityPolicy
		if err := r.client.Get(ctx, key, &policy); err != nil {
			if apierrors.IsNotFound(err) {
				continue
			}

			return fmt.Errorf("get BackendSecurityPolicy %q for status: %w", key.String(), err)
		}

		// 同名重建、新声明或正在删除的对象不能由旧裁决确认。
		if policy.UID != compiled.UID || policy.Generation != compiled.Generation || !policy.DeletionTimestamp.IsZero() {
			continue
		}

		changed := false
		for _, condition := range status.conditions {
			if meta.SetStatusCondition(&policy.Status.Conditions, condition) {
				changed = true
			}
		}

		if !changed {
			continue
		}

		if err := r.client.Status().Update(ctx, &policy); err != nil {
			return fmt.Errorf("update BackendSecurityPolicy %q status: %w", key.String(), err)
		}
	}

	return nil
}
