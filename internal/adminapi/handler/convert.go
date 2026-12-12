package handler

import (
	adminv1 "github.com/lgc202/ingate/api/admin/v1"
	"github.com/lgc202/ingate/internal/adminapi/service/upstream"
	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
)

func parentRefsFromProto(refs []*adminv1.ParentReference) []gatewayv1alpha1.ParentReference {
	result := make([]gatewayv1alpha1.ParentReference, len(refs))
	for i, ref := range refs {
		result[i] = gatewayv1alpha1.ParentReference{Name: ref.GetName(), SectionName: ref.GetSectionName()}
	}

	return result
}

func clientAuthModeFromProto(mode adminv1.ClientAuthMode) gatewayv1alpha1.ClientAuthMode {
	if mode == adminv1.ClientAuthMode_CLIENT_AUTH_MODE_NONE {
		return gatewayv1alpha1.ClientAuthModeNone
	}

	return gatewayv1alpha1.ClientAuthModeRequired
}

func clientAuthModeToProto(mode gatewayv1alpha1.ClientAuthMode) adminv1.ClientAuthMode {
	switch mode {
	case gatewayv1alpha1.ClientAuthModeNone:
		return adminv1.ClientAuthMode_CLIENT_AUTH_MODE_NONE
	case gatewayv1alpha1.ClientAuthModeRequired:
		return adminv1.ClientAuthMode_CLIENT_AUTH_MODE_REQUIRED
	default:
		return adminv1.ClientAuthMode_CLIENT_AUTH_MODE_UNSPECIFIED
	}
}

func upstreamSecurityPolicyFromProto(policy *adminv1.UpstreamSecurityPolicy) *gatewayv1alpha1.UpstreamSecurityPolicy {
	if policy == nil {
		return nil
	}

	result := &gatewayv1alpha1.UpstreamSecurityPolicy{Type: gatewayv1alpha1.UpstreamSecurityPolicyType(policy.GetType())}
	if auth := policy.GetApiKey(); auth != nil {
		result.APIKey = &gatewayv1alpha1.UpstreamAPIKeyAuth{
			SecretRef: gatewayv1alpha1.LocalSecretReference{Name: auth.GetSecretRef().GetName()},
			Header:    auth.GetHeader(),
		}
		if auth.Prefix != nil {
			result.APIKey.Prefix = new(*auth.Prefix)
		}
	}

	return result
}

func upstreamSecurityPolicyToProto(policy *gatewayv1alpha1.UpstreamSecurityPolicy) *adminv1.UpstreamSecurityPolicy {
	if policy == nil {
		return nil
	}

	result := &adminv1.UpstreamSecurityPolicy{Type: string(policy.Type)}
	if auth := policy.APIKey; auth != nil {
		result.ApiKey = &adminv1.UpstreamAPIKeyAuth{
			SecretRef: &adminv1.LocalSecretReference{Name: auth.SecretRef.Name},
			Header:    auth.Header,
		}
		if auth.Prefix != nil {
			result.ApiKey.Prefix = new(*auth.Prefix)
		}
	}

	return result
}

func upstreamCredentialSummaryToProto(summary *upstream.CredentialSummary) *adminv1.UpstreamCredentialSummary {
	if summary == nil {
		return nil
	}

	return &adminv1.UpstreamCredentialSummary{
		CredentialName:        summary.CredentialName,
		CredentialDisplayName: summary.CredentialDisplayName,
		Status:                string(summary.Status),
	}
}
