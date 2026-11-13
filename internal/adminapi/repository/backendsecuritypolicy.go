package repository

import (
	"context"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
	gatewayclient "github.com/lgc202/ingate/pkg/generated/clientset/versioned/typed/gateway/v1alpha1"
)

// BackendSecurityPolicyInfo 保留策略配置与 Controller 的只读观测状态。
type BackendSecurityPolicyInfo struct {
	Namespace  string
	Name       string
	Version    string
	CreateTime time.Time
	Generation int64
	Spec       gatewayv1alpha1.BackendSecurityPolicySpec
	Conditions []metav1.Condition
}

// BackendSecurityPolicyPage 保存原生游标页。
type BackendSecurityPolicyPage struct {
	Items         []BackendSecurityPolicyInfo
	NextPageToken string
}

// BackendSecurityPolicyListParams 保存指定 Namespace 的原生分页参数。
type BackendSecurityPolicyListParams struct {
	Namespace string
	PageSize  int32
	PageToken string
}

// BackendSecurityPolicy 直接读写 API Server 中的认证策略。
type BackendSecurityPolicy struct {
	client gatewayclient.BackendSecurityPoliciesGetter
}

// NewBackendSecurityPolicy 注入已有原生策略客户端。
func NewBackendSecurityPolicy(client gatewayclient.BackendSecurityPoliciesGetter) *BackendSecurityPolicy {
	return &BackendSecurityPolicy{client: client}
}

// Create 保存 Service 构造的原生策略，返回 API Server 补全的状态。
func (r *BackendSecurityPolicy) Create(
	ctx context.Context,
	policy *gatewayv1alpha1.BackendSecurityPolicy,
) (BackendSecurityPolicyInfo, error) {
	created, err := r.client.BackendSecurityPolicies(policy.Namespace).Create(ctx, policy.DeepCopy(), metav1.CreateOptions{})
	if err != nil {
		return BackendSecurityPolicyInfo{}, translateResourceError(err)
	}

	return backendSecurityPolicyFromAPI(created), nil
}

// Get 返回策略与 Controller 当前记录的 Conditions。
func (r *BackendSecurityPolicy) Get(
	ctx context.Context,
	namespace, name string,
) (BackendSecurityPolicyInfo, error) {
	policy, err := r.client.BackendSecurityPolicies(namespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return BackendSecurityPolicyInfo{}, translateResourceError(err)
	}

	return backendSecurityPolicyFromAPI(policy), nil
}

// List 使用原生 Limit/Continue 查询指定 Namespace 的策略。
func (r *BackendSecurityPolicy) List(
	ctx context.Context,
	params BackendSecurityPolicyListParams,
) (BackendSecurityPolicyPage, error) {
	list, err := r.client.BackendSecurityPolicies(params.Namespace).List(ctx, metav1.ListOptions{
		Limit:    int64(params.PageSize),
		Continue: params.PageToken,
	})
	if err != nil {
		return BackendSecurityPolicyPage{}, translateResourceError(err)
	}

	items := make([]BackendSecurityPolicyInfo, len(list.Items))
	for i := range list.Items {
		items[i] = backendSecurityPolicyFromAPI(&list.Items[i])
	}

	return BackendSecurityPolicyPage{Items: items, NextPageToken: list.Continue}, nil
}

// Update 替换 Spec，保留已有元数据和 Controller 状态，版本由 API Server 原子裁决。
func (r *BackendSecurityPolicy) Update(
	ctx context.Context,
	policy *gatewayv1alpha1.BackendSecurityPolicy,
) (BackendSecurityPolicyInfo, error) {
	resources := r.client.BackendSecurityPolicies(policy.Namespace)
	current, err := resources.Get(ctx, policy.Name, metav1.GetOptions{})
	if err != nil {
		return BackendSecurityPolicyInfo{}, translateResourceError(err)
	}

	if current.ResourceVersion != policy.ResourceVersion {
		return BackendSecurityPolicyInfo{}, ErrConflict
	}

	current.Spec = policy.DeepCopy().Spec
	updated, err := resources.Update(ctx, current, metav1.UpdateOptions{})
	if err != nil {
		return BackendSecurityPolicyInfo{}, translateResourceError(err)
	}

	return backendSecurityPolicyFromAPI(updated), nil
}

// Delete 使用读取到的对象身份与版本取消该策略，避免并发替换时删除其它实例。
func (r *BackendSecurityPolicy) Delete(ctx context.Context, namespace, name string) error {
	resources := r.client.BackendSecurityPolicies(namespace)
	current, err := resources.Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return translateResourceError(err)
	}

	if err := resources.Delete(ctx, name, metav1.DeleteOptions{
		Preconditions: &metav1.Preconditions{UID: new(current.UID), ResourceVersion: new(current.ResourceVersion)},
	}); err != nil {
		return translateResourceError(err)
	}

	return nil
}

func backendSecurityPolicyFromAPI(policy *gatewayv1alpha1.BackendSecurityPolicy) BackendSecurityPolicyInfo {
	snapshot := policy.DeepCopy()

	return BackendSecurityPolicyInfo{
		Namespace:  snapshot.Namespace,
		Name:       snapshot.Name,
		Version:    snapshot.ResourceVersion,
		CreateTime: snapshot.CreationTimestamp.Time,
		Generation: snapshot.Generation,
		Spec:       snapshot.Spec,
		Conditions: snapshot.Status.Conditions,
	}
}
