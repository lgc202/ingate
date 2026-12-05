package repository

import (
	"context"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/fields"
	"k8s.io/apimachinery/pkg/types"

	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
	gatewayclient "github.com/lgc202/ingate/pkg/generated/clientset/versioned/typed/gateway/v1alpha1"
)

// ConsumerKey 直接读写 API Server 中的 ConsumerKey 资源，不经过 MySQL 异步投影。
type ConsumerKey struct {
	client gatewayclient.ConsumerKeysGetter
}

// ConsumerKeyInfo 保存下游调用密钥的管理元数据与归属，不含明文密钥或哈希值。
type ConsumerKeyInfo struct {
	Namespace    string
	Name         string
	DisplayName  string
	KeyPrefix    string
	Disabled     bool
	ConsumerName string
	ExpiresAt    *time.Time
	CreateTime   time.Time
	Version      string
}

// ConsumerKeyPage 保存一页调用密钥元数据及 API Server 原生 continue 游标。
type ConsumerKeyPage struct {
	Items         []ConsumerKeyInfo
	NextPageToken string
}

// ConsumerKeyListParams 保存命名空间与 API Server 原生分页参数。
type ConsumerKeyListParams struct {
	Namespace    string
	PageSize     int32
	PageToken    string
	ConsumerName string
	ConsumerUID  types.UID
}

// NewConsumerKey 创建 ConsumerKey Repository。
func NewConsumerKey(client gatewayclient.ConsumerKeysGetter) *ConsumerKey {
	return &ConsumerKey{client: client}
}

// Create 在 API Server 中创建 ConsumerKey 并返回裁剪后的管理元数据。
func (r *ConsumerKey) Create(
	ctx context.Context,
	key *gatewayv1alpha1.ConsumerKey,
) (ConsumerKeyInfo, error) {
	created, err := r.client.ConsumerKeys(key.Namespace).Create(ctx, key.DeepCopy(), metav1.CreateOptions{})
	if err != nil {
		return ConsumerKeyInfo{}, translateResourceError(err)
	}

	return consumerKeyFromAPI(created), nil
}

// Get 从 API Server 读取指定 ConsumerKey 的管理元数据。
func (r *ConsumerKey) Get(ctx context.Context, namespace, name string) (ConsumerKeyInfo, error) {
	current, err := r.client.ConsumerKeys(namespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return ConsumerKeyInfo{}, translateResourceError(err)
	}

	return consumerKeyFromAPI(current), nil
}

// List 使用 API Server 的原生 Limit 和 Continue 游标列出指定 Namespace 下的调用密钥。
func (r *ConsumerKey) List(ctx context.Context, params ConsumerKeyListParams) (ConsumerKeyPage, error) {
	options := metav1.ListOptions{Limit: int64(params.PageSize), Continue: params.PageToken}
	if params.ConsumerName != "" {
		options.FieldSelector = fields.SelectorFromSet(fields.Set{
			"spec.consumerName":            params.ConsumerName,
			"metadata.ownerReferences.uid": string(params.ConsumerUID),
		}).String()
	}

	list, err := r.client.ConsumerKeys(params.Namespace).List(ctx, options)
	if err != nil {
		return ConsumerKeyPage{}, translateResourceError(err)
	}

	items := make([]ConsumerKeyInfo, len(list.Items))
	for i := range list.Items {
		items[i] = consumerKeyFromAPI(&list.Items[i])
	}

	return ConsumerKeyPage{Items: items, NextPageToken: list.Continue}, nil
}

// Update 核对当前版本并完整替换可编辑字段，保留调用方引用、前缀及哈希。
func (r *ConsumerKey) Update(
	ctx context.Context,
	key *gatewayv1alpha1.ConsumerKey,
) (ConsumerKeyInfo, error) {
	current, err := r.client.ConsumerKeys(key.Namespace).Get(ctx, key.Name, metav1.GetOptions{})
	if err != nil {
		return ConsumerKeyInfo{}, translateResourceError(err)
	}

	if current.ResourceVersion != key.ResourceVersion {
		return ConsumerKeyInfo{}, ErrConflict
	}

	next := current.DeepCopy()
	next.Spec.DisplayName = key.Spec.DisplayName
	next.Spec.Enabled = key.Spec.Enabled
	if key.Spec.ExpiresAt != nil {
		expiresAt := *key.Spec.ExpiresAt
		next.Spec.ExpiresAt = &expiresAt
	} else {
		next.Spec.ExpiresAt = nil
	}

	updated, err := r.client.ConsumerKeys(key.Namespace).Update(ctx, next, metav1.UpdateOptions{})
	if err != nil {
		return ConsumerKeyInfo{}, translateResourceError(err)
	}

	return consumerKeyFromAPI(updated), nil
}

// Delete 删除指定 ConsumerKey。
func (r *ConsumerKey) Delete(ctx context.Context, namespace, name string) error {
	return translateResourceError(r.client.ConsumerKeys(namespace).Delete(ctx, name, metav1.DeleteOptions{}))
}

func consumerKeyFromAPI(key *gatewayv1alpha1.ConsumerKey) ConsumerKeyInfo {
	info := ConsumerKeyInfo{
		Namespace:    key.Namespace,
		Name:         key.Name,
		DisplayName:  key.Spec.DisplayName,
		KeyPrefix:    key.Spec.KeyPrefix,
		Disabled:     !key.Spec.Enabled,
		ConsumerName: key.Spec.ConsumerName,
		CreateTime:   key.CreationTimestamp.Time,
		Version:      key.ResourceVersion,
	}
	if key.Spec.ExpiresAt != nil {
		expiresAt := key.Spec.ExpiresAt.Time
		info.ExpiresAt = &expiresAt
	}

	return info
}
