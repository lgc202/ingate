package store

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/lgc202/ingate/internal/pkg/db/postgres/jsonb"
	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
)

// UpstreamObservation 保存 API Server 中上游服务的权威配置与引用解析状态。
type UpstreamObservation struct {
	Policy     *gatewayv1alpha1.UpstreamSecurityPolicy
	Generation int64
	Conditions []metav1.Condition
}

func upstreamSecurityPolicyFromDB(policy *jsonb.UpstreamSecurityPolicy) *gatewayv1alpha1.UpstreamSecurityPolicy {
	if policy == nil {
		return nil
	}

	result := &gatewayv1alpha1.UpstreamSecurityPolicy{Type: gatewayv1alpha1.UpstreamSecurityPolicyType(policy.Type)}
	if auth := policy.APIKey; auth != nil {
		result.APIKey = &gatewayv1alpha1.UpstreamAPIKeyAuth{
			SecretRef: gatewayv1alpha1.LocalSecretReference{Name: auth.SecretName},
			Header:    auth.Header,
		}
		if auth.Prefix != nil {
			result.APIKey.Prefix = new(*auth.Prefix)
		}
	}

	return result
}
