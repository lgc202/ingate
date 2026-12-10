package handler

import (
	adminv1 "github.com/lgc202/ingate/api/admin/v1"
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
