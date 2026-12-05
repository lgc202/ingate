package repository

import (
	"context"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	coreclient "k8s.io/client-go/kubernetes/typed/core/v1"
)

// Namespace 封装声明式 API Server 的原生 Namespace 访问。
type Namespace struct {
	client coreclient.NamespacesGetter
}

// NamespaceInfo 保存对外管理接口所需的命名空间元数据。
type NamespaceInfo struct {
	Name       string
	Phase      string
	CreateTime time.Time
	Version    string
}

// NamespacePage 保留原生 continue 游标。
type NamespacePage struct {
	Items         []NamespaceInfo
	NextPageToken string
}

// NamespaceListParams 保存原生游标分页参数。
type NamespaceListParams struct {
	PageSize  int32
	PageToken string
}

// NewNamespace 创建 Namespace Repository。
func NewNamespace(client coreclient.NamespacesGetter) *Namespace {
	return &Namespace{client: client}
}

// Create 创建原生 Namespace 并返回 API Server 保存后的元数据。
func (r *Namespace) Create(ctx context.Context, namespace *corev1.Namespace) (NamespaceInfo, error) {
	created, err := r.client.Namespaces().Create(ctx, namespace.DeepCopy(), metav1.CreateOptions{})
	if err != nil {
		return NamespaceInfo{}, translateResourceError(err)
	}

	return namespaceFromAPI(created), nil
}

// List 使用原生 Limit 和 Continue 游标列出 Namespace。
func (r *Namespace) List(ctx context.Context, params NamespaceListParams) (NamespacePage, error) {
	list, err := r.client.Namespaces().List(ctx, metav1.ListOptions{
		Limit:    int64(params.PageSize),
		Continue: params.PageToken,
	})
	if err != nil {
		return NamespacePage{}, translateResourceError(err)
	}

	items := make([]NamespaceInfo, len(list.Items))
	for i := range list.Items {
		items[i] = namespaceFromAPI(&list.Items[i])
	}

	return NamespacePage{Items: items, NextPageToken: list.Continue}, nil
}

func namespaceFromAPI(namespace *corev1.Namespace) NamespaceInfo {
	return NamespaceInfo{
		Name:       namespace.Name,
		Phase:      string(namespace.Status.Phase),
		CreateTime: namespace.CreationTimestamp.Time,
		Version:    namespace.ResourceVersion,
	}
}
