package store

import (
	"context"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	coreclient "k8s.io/client-go/kubernetes/typed/core/v1"

	"github.com/lgc202/ingate/internal/adminapi/types"
)

// Namespace 封装声明式 API Server 的原生 Namespace 访问。
type Namespace struct {
	client coreclient.NamespacesGetter
}

// NewNamespaces 创建 Namespace 存储门面。
func NewNamespaces(client coreclient.NamespacesGetter) *Namespace {
	return &Namespace{client: client}
}

// Create 创建原生 Namespace 并返回 API Server 保存后的元数据。
func (n *Namespace) Create(ctx context.Context, name string) (types.Namespace, error) {
	created, err := n.client.Namespaces().Create(ctx, &corev1.Namespace{
		ObjectMeta: metav1.ObjectMeta{Name: name},
	}, metav1.CreateOptions{})
	if err != nil {
		return types.Namespace{}, translateK8sError(err)
	}

	return namespaceFromAPI(created), nil
}

// List 使用原生 Limit 和 Continue 游标列出 Namespace。
func (n *Namespace) List(ctx context.Context, params types.CursorParams) (types.Page[types.Namespace], error) {
	list, err := n.client.Namespaces().List(ctx, metav1.ListOptions{
		Limit:    int64(params.PageSize),
		Continue: params.PageToken,
	})
	if err != nil {
		return types.Page[types.Namespace]{}, translateK8sError(err)
	}

	items := make([]types.Namespace, len(list.Items))
	for i := range list.Items {
		items[i] = namespaceFromAPI(&list.Items[i])
	}

	return types.Page[types.Namespace]{Items: items, NextPageToken: list.Continue}, nil
}

func namespaceFromAPI(ns *corev1.Namespace) types.Namespace {
	return types.Namespace{
		Name:       ns.Name,
		Phase:      string(ns.Status.Phase),
		CreateTime: ns.CreationTimestamp.Time,
		Version:    ns.ResourceVersion,
	}
}
