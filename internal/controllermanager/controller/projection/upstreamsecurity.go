package projection

import (
	"github.com/lgc202/ingate/internal/adminapi/repository/mysql"
	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
)

func upstreamSecurityPolicyToMySQL(policy *gatewayv1alpha1.UpstreamSecurityPolicy) *mysql.UpstreamSecurityPolicy {
	if policy == nil {
		return nil
	}

	result := &mysql.UpstreamSecurityPolicy{Type: string(policy.Type)}
	if auth := policy.APIKey; auth != nil {
		result.APIKey = &mysql.UpstreamAPIKeyAuth{
			SecretName: auth.SecretRef.Name,
			Header:     auth.Header,
		}
		if auth.Prefix != nil {
			result.APIKey.Prefix = new(*auth.Prefix)
		}
	}

	return result
}
