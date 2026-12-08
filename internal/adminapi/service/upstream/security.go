// Package upstream 提供模型服务和 MCP 服务共用的上游凭据解析。
package upstream

import (
	"context"
	"errors"
	"reflect"
	"strings"

	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/validation/field"

	"github.com/lgc202/ingate/internal/adminapi/repository"
	"github.com/lgc202/ingate/pkg/apis/gateway"
	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
	"github.com/lgc202/ingate/pkg/apis/gateway/validation"
)

// ErrCredentialUnavailable 表示已配置的认证策略或凭据无法用于出站探测。
var ErrCredentialUnavailable = errors.New("upstream credential unavailable")

// Authentication 保存本次探测使用的请求头，密钥只用于出站请求与响应脱敏。
type Authentication struct {
	Header string
	Value  string
	apiKey string
}

// EchoesCredential 检查上游是否在探测结果中回显了密钥。
func (a Authentication) EchoesCredential(value string) bool {
	return a.apiKey != "" && strings.Contains(value, a.apiKey)
}

// ResolveAuthentication 读取同空间凭据并构造出站请求头。配置无效时拒绝发起探测。
func ResolveAuthentication(
	ctx context.Context,
	credentials *repository.Credential,
	namespace string,
	policy *gatewayv1alpha1.UpstreamSecurityPolicy,
) (Authentication, error) {
	if policy == nil {
		return Authentication{}, nil
	}

	var spec gateway.UpstreamSecurityPolicy
	if err := gatewayv1alpha1.Convert_v1alpha1_UpstreamSecurityPolicy_To_gateway_UpstreamSecurityPolicy(policy, &spec, nil); err != nil {
		return Authentication{}, ErrCredentialUnavailable
	}

	if errs := validation.ValidateUpstreamSecurityPolicy(&spec, field.NewPath("securityPolicy")); len(errs) != 0 {
		return Authentication{}, ErrCredentialUnavailable
	}

	apiKey, err := credentials.ReadAPIKey(ctx, namespace, spec.APIKey.SecretRef.Name)
	if err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return Authentication{}, err
		}

		return Authentication{}, ErrCredentialUnavailable
	}

	header, prefix := validation.ResolveUpstreamAPIKeyHeader(spec.APIKey.Header, spec.APIKey.Prefix)

	return Authentication{Header: header, Value: prefix + apiKey, apiKey: apiKey}, nil
}

// CredentialSummary 以 MySQL 投影中的凭据引用为准，通过权威对象的当前状态确认该配置是否已被协调。
func CredentialSummary(
	ctx context.Context,
	credentials *repository.Credential,
	namespace string,
	projected, current *gatewayv1alpha1.UpstreamSecurityPolicy,
	generation int64,
	conditions []metav1.Condition,
) (*repository.UpstreamCredentialSummary, error) {
	if projected == nil {
		return nil, nil
	}

	result := &repository.UpstreamCredentialSummary{Status: "PENDING"}
	if reflect.DeepEqual(projected, current) {
		result.Status = credentialStatus(generation, conditions)
	}

	if projected.APIKey == nil || projected.APIKey.SecretRef.Name == "" {
		return result, nil
	}

	result.CredentialName = projected.APIKey.SecretRef.Name
	credential, err := credentials.Get(ctx, namespace, result.CredentialName)
	if errors.Is(err, repository.ErrNotFound) {
		return result, nil
	}

	if err != nil {
		return nil, err
	}

	result.CredentialDisplayName = credential.DisplayName

	return result, nil
}

func credentialStatus(generation int64, conditions []metav1.Condition) string {
	resolved := meta.FindStatusCondition(conditions, "ResolvedRefs")
	if resolved == nil || resolved.ObservedGeneration != generation {
		return "PENDING"
	}

	// Controller 验证凭据后才验证网络后端；BackendNotFound 表示凭据已通过校验。
	if resolved.Status == metav1.ConditionTrue || resolved.Reason == "BackendNotFound" {
		return "RESOLVED"
	}

	switch resolved.Reason {
	case "SecretNotFound", "InvalidSecret", "InvalidSecurityPolicy":
		return "INVALID_REF"
	default:
		return "PENDING"
	}
}
