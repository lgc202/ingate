package gateway

import (
	"context"
	"fmt"
	"path"

	"istio.io/istio/pkg/kube/krt"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/util/workqueue"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
)

// securityPolicyStatus 保存当前声明的引用裁决，不表示凭据已下发或被数据面接受。
type securityPolicyStatus struct {
	policy     *gatewayv1alpha1.BackendSecurityPolicy
	conditions []metav1.Condition
}

// ResourceName 将状态计算结果关联到同一策略，状态回写不改变运行投影。
func (s *securityPolicyStatus) ResourceName() string {
	return path.Join(s.policy.Namespace, s.policy.Name)
}

func (s *compilationSource) registerSecurityPolicies(
	ctx context.Context,
	queue workqueue.TypedRateLimitingInterface[reconcile.Request],
) {
	s.policiesByTarget = krt.NewIndex(s.securityPolicies.projected, "target", func(policy *gatewayv1alpha1.BackendSecurityPolicy) []client.ObjectKey {
		if !policy.DeletionTimestamp.IsZero() {
			return nil
		}

		var keys []client.ObjectKey
		for _, ref := range policy.Spec.TargetRefs {
			keys = append(keys, client.ObjectKey{Namespace: policy.Namespace, Name: ref.Name})
		}

		return keys
	})
	s.policyStatuses = krt.NewPointerCollection(s.securityPolicies.projected, s.compileSecurityPolicyStatus,
		krt.WithStop(ctx.Done()), krt.WithName("gateway/security-policy-statuses"))
	s.policySync = watchCompilation(s.policyStatuses, queue)
	s.authentications = krt.NewPointerCollection(s.aiBackends.projected, s.compileModelAuthentication,
		krt.WithStop(ctx.Done()), krt.WithName("gateway/model-authentications"))
	s.authSync = watchCompilation(s.authentications, queue)
}

// compileSecurityPolicyStatus 的跨集合读取全部经过 Fetch，包含暂时缺失的引用。
// 只要策略仍存在，目标、Secret 或同目标策略变化都能触发重新裁决。
// Spec 的结构约束由 API validation 保证，此处只解析跨对象关系。
func (s *compilationSource) compileSecurityPolicyStatus(
	ctx krt.HandlerContext,
	policy *gatewayv1alpha1.BackendSecurityPolicy,
) *securityPolicyStatus {
	result := &securityPolicyStatus{policy: policy}
	if !policy.DeletionTimestamp.IsZero() {
		return result
	}

	var missingTarget, conflictedTarget string
	for _, ref := range policy.Spec.TargetRefs {
		key := client.ObjectKey{Namespace: policy.Namespace, Name: ref.Name}
		target := krt.FetchOne(ctx, s.aiBackends.projected, krt.FilterKey(path.Join(key.Namespace, key.Name)))
		if (target == nil || (*target).deleting) && missingTarget == "" {
			missingTarget = key.String()
		}

		policies := krt.Fetch(ctx, s.securityPolicies.projected, krt.FilterIndex(s.policiesByTarget, key))
		if len(policies) > 1 && conflictedTarget == "" {
			conflictedTarget = key.String()
		}
	}

	secretName := path.Join(policy.Namespace, policy.Spec.APIKey.SecretRef.Name)
	secret := krt.FetchOne(ctx, s.secrets.projected, krt.FilterKey(secretName))
	accepted := metav1.Condition{
		Type:               gatewayv1alpha1.ConditionAccepted,
		Status:             metav1.ConditionTrue,
		ObservedGeneration: policy.Generation,
		Reason:             "Accepted",
		Message:            "all policy targets exist without conflicting policies",
	}
	switch {
	case conflictedTarget != "":
		accepted.Status = metav1.ConditionFalse
		accepted.Reason = "Conflicted"
		accepted.Message = fmt.Sprintf("AIBackend %q is targeted by multiple policies", conflictedTarget)
	case missingTarget != "":
		accepted.Status = metav1.ConditionFalse
		accepted.Reason = "TargetNotFound"
		accepted.Message = fmt.Sprintf("AIBackend %q does not exist or is being deleted", missingTarget)
	}

	resolved := metav1.Condition{
		Type:               "ResolvedRefs",
		Status:             metav1.ConditionTrue,
		ObservedGeneration: policy.Generation,
		Reason:             "ResolvedRefs",
		Message:            "all policy references resolve to usable resources",
	}
	switch {
	case missingTarget != "":
		resolved.Status = metav1.ConditionFalse
		resolved.Reason = "BackendNotFound"
		resolved.Message = fmt.Sprintf("AIBackend %q does not exist or is being deleted", missingTarget)
	case secret == nil:
		resolved.Status = metav1.ConditionFalse
		resolved.Reason = "SecretNotFound"
		resolved.Message = fmt.Sprintf("Secret %q does not exist", secretName)
	case !(*secret).valid:
		resolved.Status = metav1.ConditionFalse
		resolved.Reason = "InvalidSecret"
		resolved.Message = fmt.Sprintf("Secret %q must be active and Opaque with a valid Bearer token in data.apiKey", secretName)
	}

	result.conditions = []metav1.Condition{accepted, resolved}

	return result
}

func projectSecurityPolicy(policy *gatewayv1alpha1.BackendSecurityPolicy) *gatewayv1alpha1.BackendSecurityPolicy {
	return &gatewayv1alpha1.BackendSecurityPolicy{
		ObjectMeta: projectResourceMeta(policy),
		Spec:       *policy.Spec.DeepCopy(),
	}
}
