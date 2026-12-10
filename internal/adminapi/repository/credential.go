package repository

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	coreclient "k8s.io/client-go/kubernetes/typed/core/v1"
	"k8s.io/client-go/metadata"
)

const (
	// CredentialTypeLabel 标识本管理接口拥有的 Secret 类型。
	CredentialTypeLabel = "gateway.ingate.io/credential-type"
	// CredentialTypeAPIKey 标识上游 Bearer API Key 凭据。
	CredentialTypeAPIKey = "api-key"
	// CredentialTypeTLS 标识由控制台管理的 TLS 证书。
	CredentialTypeTLS = "tls"
	// CredentialDisplayNameAnnotation 保存可修改、可重复的展示名称。
	CredentialDisplayNameAnnotation = "gateway.ingate.io/display-name"
)

// bearerAPIKey 匹配 RFC 6750 的 Bearer token 字符与尾部填充。
var bearerAPIKey = regexp.MustCompile(`^[A-Za-z0-9._~+/-]+=*$`)

// Credential 使用原生 Secret 写入和元数据查询，向上层只交付管理所需字段。
type Credential struct {
	client   coreclient.SecretsGetter
	metadata metadata.Interface
}

// CredentialInfo 是凭据元数据，响应类型中没有密钥字段。
type CredentialInfo struct {
	Namespace   string
	Name        string
	DisplayName string
	CreateTime  time.Time
	Version     string
	Type        string
}

// CredentialPage 保留原生 continue 游标。
type CredentialPage struct {
	Items         []CredentialInfo
	NextPageToken string
}

// CredentialListParams 保存元数据查询所需的 Namespace 和原生分页参数。
type CredentialListParams struct {
	Namespace string
	PageSize  int32
	PageToken string
	Type      string
}

// credentialStorageError 屏蔽可能含密钥的外部错误文本，同时保留错误分类和原因链。
type credentialStorageError struct {
	cause error
}

var secretResource = schema.GroupVersionResource{Version: "v1", Resource: "secrets"}

// NewCredential 注入同一 API Server 的原生写入与元数据客户端。
func NewCredential(client coreclient.SecretsGetter, meta metadata.Interface) *Credential {
	return &Credential{client: client, metadata: meta}
}

// Create 保存 Service 构造的 Secret，并裁剪为管理元数据。
func (r *Credential) Create(ctx context.Context, secret *corev1.Secret) (CredentialInfo, error) {
	created, err := r.client.Secrets(secret.Namespace).Create(ctx, secret.DeepCopy(), metav1.CreateOptions{})
	if err != nil {
		return CredentialInfo{}, translateCredentialError(err)
	}

	return credentialFromMetadata(created.ObjectMeta), nil
}

// Get 通过 PartialObjectMetadata 读取已纳入凭据管理的 Secret。
func (r *Credential) Get(ctx context.Context, namespace, name string) (CredentialInfo, error) {
	current, err := r.metadata.Resource(secretResource).Namespace(namespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return CredentialInfo{}, translateCredentialError(err)
	}

	if !isManagedCredential(current.Labels[CredentialTypeLabel]) {
		return CredentialInfo{}, ErrNotFound
	}

	return credentialFromMetadata(current.ObjectMeta), nil
}

// ReadAPIKey 读取已纳入凭据管理的 API Key 原文，仅限服务端向上游探测时放入出站请求头，严禁返回或写入日志。
func (r *Credential) ReadAPIKey(ctx context.Context, namespace, name string) (string, error) {
	secret, err := r.client.Secrets(namespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return "", translateCredentialError(err)
	}

	if !secret.DeletionTimestamp.IsZero() || secret.Labels[CredentialTypeLabel] != CredentialTypeAPIKey {
		return "", ErrNotFound
	}

	apiKey := secret.Data["apiKey"]
	if secret.Type != corev1.SecretTypeOpaque || !bearerAPIKey.Match(apiKey) {
		return "", ErrInvalid
	}

	return string(apiKey), nil
}

// List 使用原生标签筛选、Limit 和 Continue，不读取 Secret.data。
func (r *Credential) List(ctx context.Context, params CredentialListParams) (CredentialPage, error) {
	kind := params.Type
	if kind == "" {
		kind = CredentialTypeAPIKey
	}

	list, err := r.metadata.Resource(secretResource).Namespace(params.Namespace).List(ctx, metav1.ListOptions{
		LabelSelector: CredentialTypeLabel + "=" + kind,
		Limit:         int64(params.PageSize),
		Continue:      params.PageToken,
	})
	if err != nil {
		return CredentialPage{}, translateCredentialError(err)
	}

	items := make([]CredentialInfo, len(list.Items))
	for i, item := range list.Items {
		items[i] = credentialFromMetadata(item.ObjectMeta)
	}

	return CredentialPage{Items: items, NextPageToken: list.Continue}, nil
}

// ListMetadataByName 批量读取同空间已管理凭据的元数据，避免读取 Secret.data。
func (r *Credential) ListMetadataByName(ctx context.Context, namespace string) (map[string]CredentialInfo, error) {
	list, err := r.metadata.Resource(secretResource).Namespace(namespace).List(ctx, metav1.ListOptions{
		LabelSelector: CredentialTypeLabel + " in (" + CredentialTypeAPIKey + "," + CredentialTypeTLS + ")",
	})
	if err != nil {
		return nil, translateCredentialError(err)
	}

	result := make(map[string]CredentialInfo, len(list.Items))
	for _, item := range list.Items {
		result[item.Name] = credentialFromMetadata(item.ObjectMeta)
	}

	return result, nil
}

// Update 用 Merge Patch 修改展示名并可选替换密钥；resourceVersion 由 API Server 原子比较。
// Data 为 nil 时保留原密钥。Patch 的响应协商为元数据，避免读取保留的原密钥。
func (r *Credential) Update(ctx context.Context, secret *corev1.Secret) (CredentialInfo, error) {
	current, err := r.Get(ctx, secret.Namespace, secret.Name)
	if err != nil {
		return CredentialInfo{}, err
	}

	if kind := secret.Labels[CredentialTypeLabel]; kind != "" && kind != current.Type {
		return CredentialInfo{}, ErrInvalid
	}

	if current.Version != secret.ResourceVersion {
		return CredentialInfo{}, ErrConflict
	}

	patch := map[string]any{
		"metadata": map[string]any{
			"resourceVersion": secret.ResourceVersion,
			"annotations":     map[string]string{CredentialDisplayNameAnnotation: secret.Annotations[CredentialDisplayNameAnnotation]},
		},
	}
	if secret.Data != nil {
		patch["data"] = secret.Data
	}

	data, err := json.Marshal(patch)
	if err != nil {
		return CredentialInfo{}, fmt.Errorf("encode credential patch: %w", err)
	}

	updated, err := r.metadata.Resource(secretResource).Namespace(secret.Namespace).Patch(ctx, secret.Name, types.MergePatchType, data, metav1.PatchOptions{})
	if err != nil {
		return CredentialInfo{}, translateCredentialError(err)
	}

	return credentialFromMetadata(updated.ObjectMeta), nil
}

// Delete 在核对管理标签后，使用 UID 与版本前置条件删除同一个对象实例。
func (r *Credential) Delete(ctx context.Context, namespace, name string) error {
	resources := r.metadata.Resource(secretResource).Namespace(namespace)
	current, err := resources.Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return translateCredentialError(err)
	}

	if !isManagedCredential(current.Labels[CredentialTypeLabel]) {
		return ErrNotFound
	}

	if err := resources.Delete(ctx, name, metav1.DeleteOptions{
		Preconditions: &metav1.Preconditions{UID: new(current.UID), ResourceVersion: new(current.ResourceVersion)},
	}); err != nil {
		return translateCredentialError(err)
	}

	return nil
}

func (e *credentialStorageError) Error() string {
	var apiError apierrors.APIStatus
	if errors.As(e.cause, &apiError) {
		// API Server 的自由文本可能包含 Secret 数据。
		status := apiError.Status()

		return fmt.Sprintf("credential API server operation failed: status %d (%s)", status.Code, status.Reason)
	}

	return fmt.Sprintf("credential API server operation failed (%T)", e.cause)
}

func (e *credentialStorageError) Unwrap() error {
	return e.cause
}

func credentialFromMetadata(meta metav1.ObjectMeta) CredentialInfo {
	return CredentialInfo{
		Namespace:   meta.Namespace,
		Name:        meta.Name,
		DisplayName: meta.Annotations[CredentialDisplayNameAnnotation],
		CreateTime:  meta.CreationTimestamp.Time,
		Version:     meta.ResourceVersion,
		Type:        meta.Labels[CredentialTypeLabel],
	}
}

func isManagedCredential(kind string) bool {
	return kind == CredentialTypeAPIKey || kind == CredentialTypeTLS
}

func translateCredentialError(err error) error {
	return translateResourceError(&credentialStorageError{cause: err})
}
