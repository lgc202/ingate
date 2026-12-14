package store

import (
	"context"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/lgc202/ingate/internal/adminapi/types"
	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
	gatewayclient "github.com/lgc202/ingate/pkg/generated/clientset/versioned/typed/gateway/v1alpha1"
)

// Consumer 直接读写 API Server 中的 Consumer 资源，不经过 PostgreSQL 异步投影。
type Consumer struct {
	client gatewayclient.ConsumersGetter
}

// NewConsumers 创建 Consumer 存储门面。
func NewConsumers(client gatewayclient.ConsumersGetter) *Consumer {
	return &Consumer{client: client}
}

// Create 在 API Server 中创建 Consumer 并返回服务端保存后的状态。
func (c *Consumer) Create(ctx context.Context, namespace, name string, spec gatewayv1alpha1.ConsumerSpec) (types.Resource[gatewayv1alpha1.ConsumerSpec], error) {
	item := &gatewayv1alpha1.Consumer{
		ObjectMeta: metav1.ObjectMeta{Namespace: namespace, Name: name},
		Spec:       *spec.DeepCopy(),
	}

	return createResource(ctx, c.client.Consumers(namespace), item, consumerSpec)
}

// Get 从 API Server 读取指定 Consumer。
func (c *Consumer) Get(ctx context.Context, namespace, name string) (types.Resource[gatewayv1alpha1.ConsumerSpec], error) {
	current, err := c.client.Consumers(namespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return types.Resource[gatewayv1alpha1.ConsumerSpec]{}, translateK8sError(err)
	}

	return resourceFromObject(current, consumerSpec(current)), nil
}

// List 使用 API Server 原生 Limit 和 Continue 游标列出指定命名空间下的 Consumer。
func (c *Consumer) List(ctx context.Context, params types.CursorParams) (types.Page[types.Resource[gatewayv1alpha1.ConsumerSpec]], error) {
	list, err := c.client.Consumers(params.Namespace).List(ctx, metav1.ListOptions{
		Limit:    int64(params.PageSize),
		Continue: params.PageToken,
	})
	if err != nil {
		return types.Page[types.Resource[gatewayv1alpha1.ConsumerSpec]]{}, translateK8sError(err)
	}

	items := make([]types.Resource[gatewayv1alpha1.ConsumerSpec], len(list.Items))
	for i := range list.Items {
		items[i] = resourceFromObject(&list.Items[i], consumerSpec(&list.Items[i]))
	}

	return types.Page[types.Resource[gatewayv1alpha1.ConsumerSpec]]{
		Items:         items,
		NextPageToken: list.Continue,
	}, nil
}

// Update 核对当前版本并在 API Server 完整替换 Consumer Spec。
func (c *Consumer) Update(ctx context.Context, namespace, name, version string, spec gatewayv1alpha1.ConsumerSpec) (types.Resource[gatewayv1alpha1.ConsumerSpec], error) {
	return updateResource(
		ctx,
		c.client.Consumers(namespace),
		name,
		version,
		func(obj *gatewayv1alpha1.Consumer) { obj.Spec = *spec.DeepCopy() },
		consumerSpec,
	)
}

// Delete 删除指定 Consumer。
func (c *Consumer) Delete(ctx context.Context, namespace, name string) error {
	return translateK8sError(c.client.Consumers(namespace).Delete(ctx, name, metav1.DeleteOptions{}))
}

func consumerSpec(obj *gatewayv1alpha1.Consumer) gatewayv1alpha1.ConsumerSpec {
	return *obj.Spec.DeepCopy()
}
