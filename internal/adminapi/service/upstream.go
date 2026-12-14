package service

import (
	"context"
	"errors"
	"fmt"
	"reflect"

	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/lgc202/ingate/internal/adminapi/errno"
	"github.com/lgc202/ingate/internal/adminapi/store"
	"github.com/lgc202/ingate/internal/adminapi/types"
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

var (
	// ErrDiscoveryUnavailable 表示上游服务缺少可用的网络后端或节点，无法发起探测。
	ErrDiscoveryUnavailable = errors.New("upstream discovery unavailable")
	// ErrDiscoveryAuthFailed 表示上游拒绝凭据或凭据不可用导致探测失败。
	ErrDiscoveryAuthFailed = errors.New("upstream discovery authentication failed")
	// ErrDiscoveryFailed 表示上游探测请求失败或返回了无法解析的响应。
	ErrDiscoveryFailed = errors.New("upstream discovery failed")
	// errCredentialUnavailable 表示已配置的认证策略或凭据无法用于出站探测。
	errCredentialUnavailable = errors.New("upstream credential unavailable")
)

// CredentialStatus 表示权威对象是否已经解析凭据引用。
type CredentialStatus string

const (
	CredentialPending    CredentialStatus = "PENDING"
	CredentialResolved   CredentialStatus = "RESOLVED"
	CredentialInvalidRef CredentialStatus = "INVALID_REF"
)

// CredentialSummary 描述上游服务关联凭据的展示与解析状态。
type CredentialSummary struct {
	CredentialName        string
	CredentialDisplayName string
	Status                CredentialStatus
}

// UpstreamInfo 保存模型服务或 MCP 服务及其可选的网络后端与凭据解析摘要。
type UpstreamInfo[S any] struct {
	types.Resource[S]
	Backend           *types.Resource[gatewayv1alpha1.BackendSpec]
	CredentialSummary *CredentialSummary
}

// UpstreamListParams 保存上游服务分页、展示名匹配与摘要聚合开关。
type UpstreamListParams struct {
	types.ListParams
	IncludeSummary bool
}

type upstreamAuth struct {
	header string
	value  string
}

type upstreamObservationStore interface {
	GetObservation(ctx context.Context, namespace, name string) (store.UpstreamObservation, error)
	ListObservations(ctx context.Context, namespace string) (map[string]store.UpstreamObservation, error)
}

type upstreamSummaryReader[S any] struct {
	crud        *CRUD[S, types.ListParams]
	observer    upstreamObservationStore
	backends    *store.Backend
	credentials *store.Credential
	backendName func(S) string
	policyOf    func(S) *gatewayv1alpha1.UpstreamSecurityPolicy
}

func (r upstreamSummaryReader[S]) get(
	ctx context.Context,
	namespace, name string,
	includeSummary bool,
) (UpstreamInfo[S], error) {
	item, err := r.crud.Get(ctx, namespace, name)
	if err != nil {
		return UpstreamInfo[S]{}, err
	}

	result := UpstreamInfo[S]{Resource: item}
	if !includeSummary {
		return result, nil
	}

	backend, err := loadSingleBackend(ctx, r.backends, namespace, r.backendName(item.Spec))
	if err != nil {
		return UpstreamInfo[S]{}, err
	}

	result.Backend = backend
	policy := r.policyOf(item.Spec)
	if policy == nil {
		return result, nil
	}

	observation, err := r.observer.GetObservation(ctx, namespace, item.Name)
	if err != nil && !errors.Is(err, errno.ErrNotFound) {
		return UpstreamInfo[S]{}, err
	}

	credential, err := loadSingleCredential(ctx, r.credentials, namespace, policy)
	if err != nil {
		return UpstreamInfo[S]{}, err
	}

	result.CredentialSummary = credentialSummary(policy, observation, credential)

	return result, nil
}

func (r upstreamSummaryReader[S]) list(
	ctx context.Context,
	params UpstreamListParams,
) (types.Page[UpstreamInfo[S]], error) {
	page, err := r.crud.List(ctx, params.ListParams)
	if err != nil {
		return types.Page[UpstreamInfo[S]]{}, err
	}

	items := make([]UpstreamInfo[S], len(page.Items))
	for i, item := range page.Items {
		items[i].Resource = item
	}

	if params.IncludeSummary && len(items) > 0 {
		if err := r.enrichBatch(ctx, params.Namespace, items); err != nil {
			return types.Page[UpstreamInfo[S]]{}, err
		}
	}

	return types.Page[UpstreamInfo[S]]{
		Items:         items,
		TotalCount:    page.TotalCount,
		NextPageToken: page.NextPageToken,
	}, nil
}

func (r upstreamSummaryReader[S]) enrichBatch(
	ctx context.Context,
	namespace string,
	items []UpstreamInfo[S],
) error {
	backendNames := make([]string, len(items))
	var hasPolicy, hasCredential bool
	for i, item := range items {
		policy := r.policyOf(item.Spec)
		backendNames[i] = r.backendName(item.Spec)
		hasPolicy = hasPolicy || policy != nil
		hasCredential = hasCredential || credentialName(policy) != ""
	}

	backends, err := r.backends.GetByNames(ctx, namespace, backendNames)
	if err != nil {
		return err
	}

	var observations map[string]store.UpstreamObservation
	if hasPolicy {
		observations, err = r.observer.ListObservations(ctx, namespace)
		if err != nil {
			return err
		}
	}

	var credentials map[string]types.Credential
	if hasCredential {
		credentials, err = r.credentials.ListMetadataByName(ctx, namespace)
		if err != nil {
			return err
		}
	}

	for i, item := range items {
		policy := r.policyOf(item.Spec)
		items[i].Backend = backendSummary(backends, r.backendName(item.Spec))
		items[i].CredentialSummary = credentialSummary(
			policy,
			observations[item.Name],
			credentials[credentialName(policy)],
		)
	}

	return nil
}

func loadDiscoverableBackend(
	ctx context.Context,
	backends *store.Backend,
	namespace, name string,
) (*gatewayv1alpha1.Backend, error) {
	backend, err := backends.GetFromAPI(ctx, namespace, name)
	if err != nil {
		if errors.Is(err, errno.ErrNotFound) {
			return nil, fmt.Errorf("%w: network backend not found", ErrDiscoveryUnavailable)
		}

		return nil, err
	}

	if !backend.DeletionTimestamp.IsZero() || len(backend.Spec.Endpoints) == 0 {
		return nil, fmt.Errorf("%w: network backend is being deleted or has no endpoints", ErrDiscoveryUnavailable)
	}

	return backend, nil
}

func resolveUpstreamAuth(
	ctx context.Context,
	credentials *store.Credential,
	namespace string,
	policy *gatewayv1alpha1.UpstreamSecurityPolicy,
) (upstreamAuth, error) {
	if policy == nil || policy.APIKey == nil {
		return upstreamAuth{}, nil
	}

	header, prefix := validation.ResolveUpstreamAPIKeyHeader(policy.APIKey.Header, policy.APIKey.Prefix)
	// 保护探测协议头，兼容在当前校验规则生效前写入的资源。
	if validation.ReservedUpstreamAPIKeyHeader(header) {
		return upstreamAuth{}, errCredentialUnavailable
	}

	apiKey, err := credentials.ReadAPIKey(ctx, namespace, policy.APIKey.SecretRef.Name)
	if err != nil {
		if errors.Is(err, errno.ErrNotFound) || errors.Is(err, errno.ErrInvalid) {
			return upstreamAuth{}, fmt.Errorf("%w: %w", errCredentialUnavailable, err)
		}

		return upstreamAuth{}, err
	}

	return upstreamAuth{header: header, value: prefix + apiKey}, nil
}

func loadSingleBackend(
	ctx context.Context,
	backends *store.Backend,
	namespace, name string,
) (*types.Resource[gatewayv1alpha1.BackendSpec], error) {
	items, err := backends.GetByNames(ctx, namespace, []string{name})
	if err != nil {
		return nil, err
	}

	return backendSummary(items, name), nil
}

func loadSingleCredential(
	ctx context.Context,
	credentials *store.Credential,
	namespace string,
	policy *gatewayv1alpha1.UpstreamSecurityPolicy,
) (types.Credential, error) {
	name := credentialName(policy)
	if name == "" {
		return types.Credential{}, nil
	}

	credential, err := credentials.Get(ctx, namespace, name)
	if err != nil && !errors.Is(err, errno.ErrNotFound) {
		return types.Credential{}, err
	}

	return credential, nil
}

func backendSummary(
	backends map[string]types.Resource[gatewayv1alpha1.BackendSpec],
	name string,
) *types.Resource[gatewayv1alpha1.BackendSpec] {
	if backend, ok := backends[name]; ok {
		return &backend
	}

	return nil
}

func credentialSummary(
	projected *gatewayv1alpha1.UpstreamSecurityPolicy,
	current store.UpstreamObservation,
	credential types.Credential,
) *CredentialSummary {
	if projected == nil {
		return nil
	}

	result := &CredentialSummary{
		CredentialName:        credentialName(projected),
		CredentialDisplayName: credential.DisplayName,
		Status:                CredentialPending,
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

func credentialStatus(generation int64, conditions []metav1.Condition) CredentialStatus {
	resolved := meta.FindStatusCondition(conditions, resolvedRefsCondition)
	if resolved == nil || resolved.ObservedGeneration != generation {
		return CredentialPending
	}

	// Controller 验证凭据后才验证网络后端；BackendNotFound 表示凭据已通过校验。
	if resolved.Status == metav1.ConditionTrue || referenceReason(resolved.Reason) == backendNotFound {
		return CredentialResolved
	}

	switch referenceReason(resolved.Reason) {
	case secretNotFound, invalidSecret, invalidSecurityPolicy:
		return CredentialInvalidRef
	default:
		return CredentialPending
	}
}
