// Package upstream 提供模型服务和 MCP 服务共用的上游凭据解析。
package upstream

import (
	"context"
	"errors"
	"fmt"
	"reflect"

	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/lgc202/ingate/internal/adminapi/repository"
	"github.com/lgc202/ingate/internal/pkg/aidataplane"
	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
	"github.com/lgc202/ingate/pkg/apis/gateway/validation"
)

type referenceReason string

const (
	resolvedRefsCondition string          = "ResolvedRefs"
	backendNotFound       referenceReason = "BackendNotFound"
	secretNotFound        referenceReason = "SecretNotFound"
	invalidSecret         referenceReason = "InvalidSecret"
	invalidSecurityPolicy referenceReason = "InvalidSecurityPolicy"
)

// ErrCredentialUnavailable 表示已配置的认证策略或凭据无法用于出站探测。
var ErrCredentialUnavailable = errors.New("upstream credential unavailable")

// Authentication 保存本次探测使用的出站请求头。
type Authentication struct {
	Header string
	Value  string
}

// ResolveAuthentication 读取同空间凭据并构造出站请求头。策略来自 API Server 中已校验的资源。
func ResolveAuthentication(
	ctx context.Context,
	credentials *repository.Credential,
	namespace string,
	policy *gatewayv1alpha1.UpstreamSecurityPolicy,
) (Authentication, error) {
	if policy == nil || policy.APIKey == nil {
		return Authentication{}, nil
	}

	header, prefix := validation.ResolveUpstreamAPIKeyHeader(policy.APIKey.Header, policy.APIKey.Prefix)
	// 保护探测协议头，兼容在当前校验规则生效前写入的资源。
	if aidataplane.ReservedUpstreamAPIKeyHeader(header) {
		return Authentication{}, ErrCredentialUnavailable
	}

	apiKey, err := credentials.ReadAPIKey(ctx, namespace, policy.APIKey.SecretRef.Name)
	if err != nil {
		if errors.Is(err, repository.ErrNotFound) || errors.Is(err, repository.ErrInvalid) {
			return Authentication{}, fmt.Errorf("%w: %w", ErrCredentialUnavailable, err)
		}

		return Authentication{}, err
	}

	return Authentication{Header: header, Value: prefix + apiKey}, nil
}

func credentialSummary(
	projected *gatewayv1alpha1.UpstreamSecurityPolicy,
	current repository.UpstreamObservation,
	credential repository.CredentialInfo,
) *repository.UpstreamCredentialSummary {
	if projected == nil {
		return nil
	}

	result := &repository.UpstreamCredentialSummary{
		CredentialName:        credentialName(projected),
		CredentialDisplayName: credential.DisplayName,
		Status:                repository.UpstreamCredentialPending,
	}
	if reflect.DeepEqual(projected, current.Policy) {
		result.Status = credentialStatus(current.Generation, current.Conditions)
	}

	return result
}

func credentialName(policy *gatewayv1alpha1.UpstreamSecurityPolicy) string {
	if policy == nil || policy.APIKey == nil {
		return ""
	}

	return policy.APIKey.SecretRef.Name
}

func credentialStatus(generation int64, conditions []metav1.Condition) repository.UpstreamCredentialStatus {
	resolved := meta.FindStatusCondition(conditions, resolvedRefsCondition)
	if resolved == nil || resolved.ObservedGeneration != generation {
		return repository.UpstreamCredentialPending
	}

	// Controller 验证凭据后才验证网络后端；BackendNotFound 表示凭据已通过校验。
	if resolved.Status == metav1.ConditionTrue || referenceReason(resolved.Reason) == backendNotFound {
		return repository.UpstreamCredentialResolved
	}

	switch referenceReason(resolved.Reason) {
	case secretNotFound, invalidSecret, invalidSecurityPolicy:
		return repository.UpstreamCredentialInvalidRef
	default:
		return repository.UpstreamCredentialPending
	}
}
