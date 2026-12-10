package gateway

import (
	"path"

	"k8s.io/apimachinery/pkg/util/validation/field"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/lgc202/ingate/pkg/apis/gateway"
	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
	"github.com/lgc202/ingate/pkg/apis/gateway/validation"
)

// backendSecurityPolicy 保存认证元数据。非空策略校验失败时禁止转发。
type backendSecurityPolicy struct {
	authRef           string
	authHeader        string
	authPrefix        string
	secretKey         string
	hasSecurityPolicy bool
	policyInvalid     bool
}

// backendAuthentication 记录一个服务直接引用的凭据。Secret 轮转不改变关联键。
type backendAuthentication struct {
	policy backendSecurityPolicy
	secret *credentialSecret
}

func compileBackendSecurityPolicy(key client.ObjectKey, policy *gatewayv1alpha1.UpstreamSecurityPolicy) backendSecurityPolicy {
	if policy == nil {
		return backendSecurityPolicy{}
	}

	internal := gateway.UpstreamSecurityPolicy{Type: gateway.UpstreamSecurityPolicyType(policy.Type)}
	if policy.APIKey != nil {
		internal.APIKey = &gateway.UpstreamAPIKeyAuth{
			SecretRef: gateway.LocalSecretReference{Name: policy.APIKey.SecretRef.Name},
			Header:    policy.APIKey.Header,
			Prefix:    policy.APIKey.Prefix,
		}
	}

	if len(validation.ValidateUpstreamSecurityPolicy(&internal, field.NewPath("securityPolicy"))) != 0 {
		return backendSecurityPolicy{hasSecurityPolicy: true, policyInvalid: true}
	}

	secretKey := path.Join(key.Namespace, policy.APIKey.SecretRef.Name)
	header, prefix := validation.ResolveUpstreamAPIKeyHeader(policy.APIKey.Header, policy.APIKey.Prefix)

	return backendSecurityPolicy{
		authRef:           "authentication/" + secretKey,
		authHeader:        header,
		authPrefix:        prefix,
		secretKey:         secretKey,
		hasSecurityPolicy: true,
	}
}
