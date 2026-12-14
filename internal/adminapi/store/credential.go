package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/selection"
	k8stypes "k8s.io/apimachinery/pkg/types"
	coreclient "k8s.io/client-go/kubernetes/typed/core/v1"
	"k8s.io/client-go/metadata"

	"github.com/lgc202/ingate/internal/adminapi/errno"
	"github.com/lgc202/ingate/internal/adminapi/types"
)

const (
	// CredentialTypeLabel 标识本管理接口拥有的 Secret 类型。
	CredentialTypeLabel = "gateway.ingate.io/credential-type"
	// CredentialDisplayNameAnnotation 保存可修改、可重复的展示名称。
	CredentialDisplayNameAnnotation = "gateway.ingate.io/display-name"
)

var (
	// bearerAPIKey 匹配 RFC 6750 的 Bearer token 字符与尾部填充。
	bearerAPIKey              = regexp.MustCompile(`^[A-Za-z0-9._~+/-]+=*$`)
	secretResource            = schema.GroupVersionResource{Version: "v1", Resource: "secrets"}
	managedCredentialSelector = mustManagedCredentialSelector()
)

type secretMergePatch struct {
	Metadata secretMergePatchMeta `json:"metadata"`
	Data     map[string][]byte    `json:"data,omitempty"`
}

type secretMergePatchMeta struct {
	ResourceVersion string            `json:"resourceVersion"`
	Annotations     map[string]string `json:"annotations"`
}

// Credential 使用原生 Secret 写入和元数据查询，向上层只交付管理所需字段。
type Credential struct {
	client   coreclient.SecretsGetter
	metadata metadata.Interface
}

// CredentialWrite 保存写入或轮换凭据所需的数据；Update 时 Type 为空表示保留现有密钥材料。
type CredentialWrite struct {
	Namespace   string
	Name        string
	Version     string
	DisplayName string
	Type        string
	APIKey      string
	TLSCertPEM  []byte
	TLSKeyPEM   []byte
}

// credentialStorageError 屏蔽可能含密钥的外部错误文本，同时保留错误分类和原因链。
type credentialStorageError struct {
	cause error
}

// NewCredentials 注入同一 API Server 的原生写入与元数据客户端。
func NewCredentials(client coreclient.SecretsGetter, meta metadata.Interface) *Credential {
	return &Credential{client: client, metadata: meta}
}

// Create 将凭据材料封装为受管 Secret 并保存，对外仅返回管理元数据。
func (c *Credential) Create(ctx context.Context, input CredentialWrite) (types.Credential, error) {
	secretType, data := secretData(input)
	secret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Namespace:   input.Namespace,
			Name:        input.Name,
			Labels:      map[string]string{CredentialTypeLabel: input.Type},
			Annotations: map[string]string{CredentialDisplayNameAnnotation: input.DisplayName},
		},
		Type: secretType,
		Data: data,
	}

	created, err := c.client.Secrets(input.Namespace).Create(ctx, secret, metav1.CreateOptions{})
	if err != nil {
		return types.Credential{}, translateCredentialError(err)
	}

	return credentialFromMetadata(created.ObjectMeta), nil
}

// Get 通过 PartialObjectMetadata 读取已纳入凭据管理的 Secret。
func (c *Credential) Get(ctx context.Context, namespace, name string) (types.Credential, error) {
	current, err := c.metadata.Resource(secretResource).Namespace(namespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return types.Credential{}, translateCredentialError(err)
	}

	if !isManagedCredential(current.Labels[CredentialTypeLabel]) {
		return types.Credential{}, errno.ErrNotFound
	}

	return credentialFromMetadata(current.ObjectMeta), nil
}

// ReadAPIKey 读取已纳入凭据管理的 API Key 原文，仅限服务端向上游探测时放入出站请求头，严禁返回或写入日志。
func (c *Credential) ReadAPIKey(ctx context.Context, namespace, name string) (string, error) {
	secret, err := c.client.Secrets(namespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return "", translateCredentialError(err)
	}

	if !secret.DeletionTimestamp.IsZero() || secret.Labels[CredentialTypeLabel] != types.CredentialTypeAPIKey {
		return "", errno.ErrNotFound
	}

	apiKey := secret.Data["apiKey"]
	if secret.Type != corev1.SecretTypeOpaque || !bearerAPIKey.Match(apiKey) {
		return "", errno.ErrInvalid
	}

	return string(apiKey), nil
}

// List 使用原生标签筛选、Limit 和 Continue，不读取 Secret.data。
func (c *Credential) List(ctx context.Context, params types.CredentialListParams) (types.Page[types.Credential], error) {
	kind := params.Type
	if kind == "" {
		kind = types.CredentialTypeAPIKey
	}

	list, err := c.metadata.Resource(secretResource).Namespace(params.Namespace).List(ctx, metav1.ListOptions{
		LabelSelector: labels.SelectorFromSet(labels.Set{CredentialTypeLabel: kind}).String(),
		Limit:         int64(params.PageSize),
		Continue:      params.PageToken,
	})
	if err != nil {
		return types.Page[types.Credential]{}, translateCredentialError(err)
	}

	items := make([]types.Credential, len(list.Items))
	for i, item := range list.Items {
		items[i] = credentialFromMetadata(item.ObjectMeta)
	}

	return types.Page[types.Credential]{Items: items, NextPageToken: list.Continue}, nil
}

// ListMetadataByName 批量读取同空间已管理凭据的元数据，避免读取 Secret.data。
func (c *Credential) ListMetadataByName(ctx context.Context, namespace string) (map[string]types.Credential, error) {
	list, err := c.metadata.Resource(secretResource).Namespace(namespace).List(ctx, metav1.ListOptions{
		LabelSelector: managedCredentialSelector,
	})
	if err != nil {
		return nil, translateCredentialError(err)
	}

	result := make(map[string]types.Credential, len(list.Items))
	for _, item := range list.Items {
		result[item.Name] = credentialFromMetadata(item.ObjectMeta)
	}

	return result, nil
}

// Update 用 Merge Patch 修改展示名并可选替换密钥；resourceVersion 由 API Server 原子比较。
// Type 为空时保留原密钥。Patch 响应协商为元数据，避免读取保留的原密钥。
func (c *Credential) Update(ctx context.Context, input CredentialWrite) (types.Credential, error) {
	current, err := c.Get(ctx, input.Namespace, input.Name)
	if err != nil {
		return types.Credential{}, err
	}

	if input.Type != "" && input.Type != current.Type {
		return types.Credential{}, errno.ErrInvalid
	}

	if current.Version != input.Version {
		return types.Credential{}, errno.ErrConflict
	}

	patch := secretMergePatch{
		Metadata: secretMergePatchMeta{
			ResourceVersion: input.Version,
			Annotations:     map[string]string{CredentialDisplayNameAnnotation: input.DisplayName},
		},
	}
	if _, data := secretData(input); data != nil {
		patch.Data = data
	}

	payload, err := json.Marshal(patch)
	if err != nil {
		return types.Credential{}, fmt.Errorf("encode credential patch: %w", err)
	}

	updated, err := c.metadata.Resource(secretResource).Namespace(input.Namespace).Patch(ctx, input.Name, k8stypes.MergePatchType, payload, metav1.PatchOptions{})
	if err != nil {
		return types.Credential{}, translateCredentialError(err)
	}

	return credentialFromMetadata(updated.ObjectMeta), nil
}

// Delete 在核对管理标签后，使用 UID 与版本前置条件删除同一个对象实例。
func (c *Credential) Delete(ctx context.Context, namespace, name string) error {
	resources := c.metadata.Resource(secretResource).Namespace(namespace)
	current, err := resources.Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return translateCredentialError(err)
	}

	if !isManagedCredential(current.Labels[CredentialTypeLabel]) {
		return errno.ErrNotFound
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

func secretData(input CredentialWrite) (corev1.SecretType, map[string][]byte) {
	switch input.Type {
	case types.CredentialTypeAPIKey:
		return corev1.SecretTypeOpaque, map[string][]byte{"apiKey": []byte(input.APIKey)}
	case types.CredentialTypeTLS:
		return corev1.SecretTypeTLS, map[string][]byte{
			corev1.TLSCertKey:       input.TLSCertPEM,
			corev1.TLSPrivateKeyKey: input.TLSKeyPEM,
		}
	default:
		return "", nil
	}
}

func credentialFromMetadata(meta metav1.ObjectMeta) types.Credential {
	return types.Credential{
		Namespace:   meta.Namespace,
		Name:        meta.Name,
		DisplayName: meta.Annotations[CredentialDisplayNameAnnotation],
		CreateTime:  meta.CreationTimestamp.Time,
		Version:     meta.ResourceVersion,
		Type:        meta.Labels[CredentialTypeLabel],
	}
}

func isManagedCredential(kind string) bool {
	return kind == types.CredentialTypeAPIKey || kind == types.CredentialTypeTLS
}

func mustManagedCredentialSelector() string {
	req, err := labels.NewRequirement(
		CredentialTypeLabel,
		selection.In,
		[]string{types.CredentialTypeAPIKey, types.CredentialTypeTLS},
	)
	if err != nil {
		panic(err)
	}

	return labels.NewSelector().Add(*req).String()
}

func translateCredentialError(err error) error {
	return translateK8sError(&credentialStorageError{cause: err})
}
