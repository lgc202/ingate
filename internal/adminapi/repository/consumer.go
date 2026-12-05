package repository

import (
	"context"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"

	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
	gatewayclient "github.com/lgc202/ingate/pkg/generated/clientset/versioned/typed/gateway/v1alpha1"
)

// Consumer 通过 API Server 管理调用方。
type Consumer struct {
	client gatewayclient.ConsumersGetter
}

// ConsumerInfo 保存调用方的管理元数据。
type ConsumerInfo struct {
	Namespace   string
	Name        string
	DisplayName string
	CreateTime  time.Time
	Version     string
	UID         types.UID
	Terminating bool
}

// ConsumerPage 保存一页调用方及 API Server 原生 continue 游标。
type ConsumerPage struct {
	Items         []ConsumerInfo
	NextPageToken string
}

// ConsumerListParams 保存命名空间与 API Server 原生分页参数。
type ConsumerListParams struct {
	Namespace string
	PageSize  int32
	PageToken string
}

// NewConsumer 创建 Consumer Repository。
func NewConsumer(client gatewayclient.ConsumersGetter) *Consumer {
	return &Consumer{client: client}
}

// Create 在 API Server 中创建 Consumer 并返回裁剪后的管理元数据。
func (r *Consumer) Create(
	ctx context.Context,
	consumer *gatewayv1alpha1.Consumer,
) (ConsumerInfo, error) {
	created, err := r.client.Consumers(consumer.Namespace).Create(ctx, consumer.DeepCopy(), metav1.CreateOptions{})
	if err != nil {
		return ConsumerInfo{}, translateResourceError(err)
	}

	return consumerFromAPI(created), nil
}

// Get 从 API Server 读取指定 Consumer 的管理元数据。
func (r *Consumer) Get(ctx context.Context, namespace, name string) (ConsumerInfo, error) {
	current, err := r.client.Consumers(namespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return ConsumerInfo{}, translateResourceError(err)
	}

	return consumerFromAPI(current), nil
}

// List 使用 API Server 的原生 Limit 和 Continue 游标列出指定 Namespace 下的调用方。
func (r *Consumer) List(ctx context.Context, params ConsumerListParams) (ConsumerPage, error) {
	list, err := r.client.Consumers(params.Namespace).List(ctx, metav1.ListOptions{
		Limit:    int64(params.PageSize),
		Continue: params.PageToken,
	})
	if err != nil {
		return ConsumerPage{}, translateResourceError(err)
	}

	items := make([]ConsumerInfo, len(list.Items))
	for i := range list.Items {
		items[i] = consumerFromAPI(&list.Items[i])
	}

	return ConsumerPage{Items: items, NextPageToken: list.Continue}, nil
}

// Update 按读取版本更新调用方的展示名称。
func (r *Consumer) Update(
	ctx context.Context,
	consumer *gatewayv1alpha1.Consumer,
) (ConsumerInfo, error) {
	current, err := r.client.Consumers(consumer.Namespace).Get(ctx, consumer.Name, metav1.GetOptions{})
	if err != nil {
		return ConsumerInfo{}, translateResourceError(err)
	}

	if current.ResourceVersion != consumer.ResourceVersion {
		return ConsumerInfo{}, ErrConflict
	}

	next := current.DeepCopy()
	next.Spec.DisplayName = consumer.Spec.DisplayName

	updated, err := r.client.Consumers(consumer.Namespace).Update(ctx, next, metav1.UpdateOptions{})
	if err != nil {
		return ConsumerInfo{}, translateResourceError(err)
	}

	return consumerFromAPI(updated), nil
}

// Delete 删除指定 Consumer。
func (r *Consumer) Delete(ctx context.Context, namespace, name string) error {
	return translateResourceError(r.client.Consumers(namespace).Delete(ctx, name, metav1.DeleteOptions{}))
}

func consumerFromAPI(consumer *gatewayv1alpha1.Consumer) ConsumerInfo {
	return ConsumerInfo{
		Namespace:   consumer.Namespace,
		Name:        consumer.Name,
		DisplayName: consumer.Spec.DisplayName,
		CreateTime:  consumer.CreationTimestamp.Time,
		Version:     consumer.ResourceVersion,
		UID:         consumer.UID,
		Terminating: !consumer.DeletionTimestamp.IsZero(),
	}
}
