package repository

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/lgc202/ingate/internal/pkg/projection/mysql"
	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
)

// UpstreamCredentialSummary 是上游服务关联凭据的只读状态摘要。
type UpstreamCredentialSummary struct {
	CredentialName        string
	CredentialDisplayName string
	Status                UpstreamCredentialStatus
}

// UpstreamCredentialStatus 表示权威对象是否已经解析凭据引用。
type UpstreamCredentialStatus string

const (
	UpstreamCredentialPending    UpstreamCredentialStatus = "PENDING"
	UpstreamCredentialResolved   UpstreamCredentialStatus = "RESOLVED"
	UpstreamCredentialInvalidRef UpstreamCredentialStatus = "INVALID_REF"
)

// UpstreamBackend 保存两类上游服务的配置引用和可选摘要。
type UpstreamBackend struct {
	Name              string
	BackendRef        gatewayv1alpha1.BackendReference
	SecurityPolicy    *gatewayv1alpha1.UpstreamSecurityPolicy
	Backend           *BackendInfo
	CredentialSummary *UpstreamCredentialSummary
}

// UpstreamObservation 保存 API Server 中的当前配置与解析状态。
type UpstreamObservation struct {
	Policy     *gatewayv1alpha1.UpstreamSecurityPolicy
	Generation int64
	Conditions []metav1.Condition
}

func upstreamSecurityPolicyFromMySQL(policy *mysql.UpstreamSecurityPolicy) *gatewayv1alpha1.UpstreamSecurityPolicy {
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
