package store

import (
	"context"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/fields"
	k8stypes "k8s.io/apimachinery/pkg/types"

	"github.com/lgc202/ingate/internal/adminapi/errno"
	"github.com/lgc202/ingate/internal/adminapi/types"
	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
	gatewayclient "github.com/lgc202/ingate/pkg/generated/clientset/versioned/typed/gateway/v1alpha1"
)

// ConsumerKey 直接读写 API Server 中的 ConsumerKey 资源，不经过 PostgreSQL 异步投影。
type ConsumerKey struct {
	client gatewayclient.ConsumerKeysGetter
}

// ConsumerKeyCreate 保存创建调用密钥并绑定所属 Consumer 所需的全部字段。
type ConsumerKeyCreate struct {
	Namespace    string
	Name         string
	DisplayName  string
	KeyPrefix    string
	KeyHash      string
	Disabled     bool
	ConsumerName string
	ConsumerUID  string
	ExpiresAt    *time.Time
}

// ConsumerKeyUpdate 保存按乐观锁更新调用密钥可编辑字段的参数。
type ConsumerKeyUpdate struct {
	Namespace   string
	Name        string
	Version     string
	DisplayName string
	Disabled    bool
	ExpiresAt   *time.Time
}

// ConsumerKeyListParams 保存命名空间、调用方过滤与 API Server 原生游标分页参数。
type ConsumerKeyListParams struct {
	types.ConsumerKeyListParams
	ConsumerUID string
}

// NewConsumerKeys 创建 ConsumerKey 存储门面。
func NewConsumerKeys(client gatewayclient.ConsumerKeysGetter) *ConsumerKey {
	return &ConsumerKey{client: client}
}

// Create 在 API Server 中创建 ConsumerKey 并返回裁剪后的管理元数据。
func (k *ConsumerKey) Create(ctx context.Context, input ConsumerKeyCreate) (types.ConsumerKey, error) {
	key := &gatewayv1alpha1.ConsumerKey{
		ObjectMeta: metav1.ObjectMeta{
			Namespace: input.Namespace,
			Name:      input.Name,
			OwnerReferences: []metav1.OwnerReference{{
				APIVersion: gatewayv1alpha1.SchemeGroupVersion.String(),
				Kind:       "Consumer",
				Name:       input.ConsumerName,
				UID:        k8stypes.UID(input.ConsumerUID),
			}},
		},
		Spec: gatewayv1alpha1.ConsumerKeySpec{
			DisplayName:  input.DisplayName,
			KeyPrefix:    input.KeyPrefix,
			KeyHash:      input.KeyHash,
			Enabled:      !input.Disabled,
			ConsumerName: input.ConsumerName,
		},
	}
	if input.ExpiresAt != nil {
		expiresAt := metav1.NewTime(input.ExpiresAt.UTC())
		key.Spec.ExpiresAt = &expiresAt
	}

	created, err := k.client.ConsumerKeys(input.Namespace).Create(ctx, key, metav1.CreateOptions{})
	if err != nil {
		return types.ConsumerKey{}, translateK8sError(err)
	}

	return consumerKeyFromAPI(created), nil
}

// Get 从 API Server 读取指定 ConsumerKey 的管理元数据。
func (k *ConsumerKey) Get(ctx context.Context, namespace, name string) (types.ConsumerKey, error) {
	current, err := k.client.ConsumerKeys(namespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return types.ConsumerKey{}, translateK8sError(err)
	}

	return consumerKeyFromAPI(current), nil
}

// List 使用 API Server 原生 Limit 和 Continue 游标列出指定命名空间下的调用密钥。
func (k *ConsumerKey) List(ctx context.Context, params ConsumerKeyListParams) (types.Page[types.ConsumerKey], error) {
	options := metav1.ListOptions{Limit: int64(params.PageSize), Continue: params.PageToken}
	if params.ConsumerName != "" {
		options.FieldSelector = fields.SelectorFromSet(fields.Set{
			"spec.consumerName":            params.ConsumerName,
			"metadata.ownerReferences.uid": params.ConsumerUID,
		}).String()
	}

	list, err := k.client.ConsumerKeys(params.Namespace).List(ctx, options)
	if err != nil {
		return types.Page[types.ConsumerKey]{}, translateK8sError(err)
	}

	items := make([]types.ConsumerKey, len(list.Items))
	for i := range list.Items {
		items[i] = consumerKeyFromAPI(&list.Items[i])
	}

	return types.Page[types.ConsumerKey]{Items: items, NextPageToken: list.Continue}, nil
}

// Update 核对当前版本并完整替换可编辑字段，保留调用方引用、前缀及哈希。
func (k *ConsumerKey) Update(ctx context.Context, input ConsumerKeyUpdate) (types.ConsumerKey, error) {
	current, err := k.client.ConsumerKeys(input.Namespace).Get(ctx, input.Name, metav1.GetOptions{})
	if err != nil {
		return types.ConsumerKey{}, translateK8sError(err)
	}

	if current.ResourceVersion != input.Version {
		return types.ConsumerKey{}, errno.ErrConflict
	}

	next := current.DeepCopy()
	next.Spec.DisplayName = input.DisplayName
	next.Spec.Enabled = !input.Disabled
	if input.ExpiresAt != nil {
		expiresAt := metav1.NewTime(input.ExpiresAt.UTC())
		next.Spec.ExpiresAt = &expiresAt
	} else {
		next.Spec.ExpiresAt = nil
	}

	updated, err := k.client.ConsumerKeys(input.Namespace).Update(ctx, next, metav1.UpdateOptions{})
	if err != nil {
		return types.ConsumerKey{}, translateK8sError(err)
	}

	return consumerKeyFromAPI(updated), nil
}

// Delete 删除指定 ConsumerKey。
func (k *ConsumerKey) Delete(ctx context.Context, namespace, name string) error {
	return translateK8sError(k.client.ConsumerKeys(namespace).Delete(ctx, name, metav1.DeleteOptions{}))
}

func consumerKeyFromAPI(key *gatewayv1alpha1.ConsumerKey) types.ConsumerKey {
	info := types.ConsumerKey{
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
