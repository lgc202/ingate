// Package credential 管理上游 API Key 和入口 TLS 证书。
package credential

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"strings"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/lgc202/ingate/internal/adminapi/repository"
	"github.com/lgc202/ingate/internal/pkg/tlscert"
)

var (
	// ErrInvalidArgument 表示凭据参数或原生 Secret 约束不合法。
	ErrInvalidArgument = errors.New("invalid credential argument")
	// ErrAlreadyExists 表示生成的技术标识已经存在。
	ErrAlreadyExists = errors.New("credential already exists")
	// ErrNotFound 表示指定凭据不存在。
	ErrNotFound = errors.New("credential not found")
	// ErrConflict 表示凭据在读取后已发生变化。
	ErrConflict = errors.New("credential version conflict")
)

// CreateParams 保存创建凭据的可写字段，结构约束由协议入口校验。
type CreateParams struct {
	Namespace   string
	DisplayName string
	APIKey      string
	TLS         *TLSCertificate
}

// UpdateParams 中 APIKey 为 nil 时保留当前密钥。
type UpdateParams struct {
	Namespace   string
	Name        string
	Version     string
	DisplayName string
	APIKey      *string
	TLS         *TLSCertificate
}

// TLSCertificate 保存同时上传的 PEM 证书链和私钥。
type TLSCertificate struct {
	Certificate string
	PrivateKey  string
}

// ListParams 保存协议边界已补齐默认值的原生游标分页参数。
type ListParams struct {
	Namespace string
	PageSize  int32
	PageToken string
	Type      string
}

// Service 依赖具体的凭据资源门面，返回类型只包含元数据。
type Service struct {
	credentials *repository.Credential
}

// New 创建凭据 Service。
func New(credentials *repository.Credential) *Service {
	return &Service{credentials: credentials}
}

// Create 生成稳定标识并保存原生 Secret，展示名称允许重复。
func (s *Service) Create(ctx context.Context, params CreateParams) (repository.CredentialInfo, error) {
	kind, secretType, data, err := credentialData(params.APIKey, params.TLS)
	if err != nil || data == nil {
		return repository.CredentialInfo{}, ErrInvalidArgument
	}

	secret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Namespace:   params.Namespace,
			Name:        "credential-" + strings.ToLower(rand.Text()),
			Labels:      map[string]string{repository.CredentialTypeLabel: kind},
			Annotations: map[string]string{repository.CredentialDisplayNameAnnotation: params.DisplayName},
		},
		Type: secretType,
		Data: data,
	}

	created, err := s.credentials.Create(ctx, secret)
	if err != nil {
		return repository.CredentialInfo{}, translateRepositoryError(err)
	}

	return created, nil
}

// Get 返回指定凭据的元数据。
func (s *Service) Get(ctx context.Context, namespace, name string) (repository.CredentialInfo, error) {
	credential, err := s.credentials.Get(ctx, namespace, name)
	if err != nil {
		return repository.CredentialInfo{}, translateRepositoryError(err)
	}

	return credential, nil
}

// List 返回当前游标页及下一页游标。
func (s *Service) List(ctx context.Context, params ListParams) (repository.CredentialPage, error) {
	page, err := s.credentials.List(ctx, repository.CredentialListParams{
		Namespace: params.Namespace,
		PageSize:  params.PageSize,
		PageToken: params.PageToken,
		Type:      params.Type,
	})
	if err != nil {
		return repository.CredentialPage{}, translateRepositoryError(err)
	}

	return page, nil
}

// Update 修改展示名称，并在提交新材料时轮换同类型凭据。
func (s *Service) Update(ctx context.Context, params UpdateParams) (repository.CredentialInfo, error) {
	var apiKey string
	if params.APIKey != nil {
		apiKey = *params.APIKey
	}

	kind, _, data, err := credentialData(apiKey, params.TLS)
	if err != nil {
		return repository.CredentialInfo{}, err
	}

	secret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Namespace:       params.Namespace,
			Name:            params.Name,
			ResourceVersion: params.Version,
			Labels:          map[string]string{repository.CredentialTypeLabel: kind},
			Annotations:     map[string]string{repository.CredentialDisplayNameAnnotation: params.DisplayName},
		},
		Data: data,
	}

	updated, err := s.credentials.Update(ctx, secret)
	if err != nil {
		return repository.CredentialInfo{}, translateRepositoryError(err)
	}

	return updated, nil
}

// Delete 删除指定凭据，数据面撤销沿既有 Secret 分发链路传播。
func (s *Service) Delete(ctx context.Context, namespace, name string) error {
	return translateRepositoryError(s.credentials.Delete(ctx, namespace, name))
}

func credentialData(apiKey string, certificate *TLSCertificate) (string, corev1.SecretType, map[string][]byte, error) {
	if certificate == nil {
		if apiKey == "" {
			return "", "", nil, nil
		}

		return repository.CredentialTypeAPIKey, corev1.SecretTypeOpaque, map[string][]byte{"apiKey": []byte(apiKey)}, nil
	}

	if apiKey != "" {
		return "", "", nil, ErrInvalidArgument
	}

	key := []byte(certificate.PrivateKey)
	chain, err := tlscert.Parse([]byte(certificate.Certificate), key)
	if err != nil {
		return "", "", nil, ErrInvalidArgument
	}

	return repository.CredentialTypeTLS, corev1.SecretTypeTLS, map[string][]byte{
		corev1.TLSCertKey: chain.PEM, corev1.TLSPrivateKeyKey: key,
	}, nil
}

func translateRepositoryError(err error) error {
	switch {
	case errors.Is(err, repository.ErrInvalid):
		return fmt.Errorf("%w: %w", ErrInvalidArgument, err)
	case errors.Is(err, repository.ErrAlreadyExists):
		return fmt.Errorf("%w: %w", ErrAlreadyExists, err)
	case errors.Is(err, repository.ErrNotFound):
		return fmt.Errorf("%w: %w", ErrNotFound, err)
	case errors.Is(err, repository.ErrConflict):
		return fmt.Errorf("%w: %w", ErrConflict, err)
	default:
		return err
	}
}
