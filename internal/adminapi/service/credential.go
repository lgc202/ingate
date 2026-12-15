package service

import (
	"cmp"
	"context"
	"crypto/rand"
	"fmt"
	"strings"

	"github.com/lgc202/ingate/internal/adminapi/store"
	"github.com/lgc202/ingate/internal/adminapi/types"
	"github.com/lgc202/ingate/internal/pkg/tlscert"
)

const defaultCursorPageSize int32 = 50

// TLSCertificate 保存同时上传的 PEM 证书链和私钥。
type TLSCertificate struct {
	Certificate string
	PrivateKey  string
}

// CredentialCreateParams 保存创建凭据的可写字段。
type CredentialCreateParams struct {
	Namespace   string
	DisplayName string
	APIKey      string
	TLS         *TLSCertificate
}

// CredentialUpdateParams 中 APIKey 与 TLS 为 nil 时保留当前密钥。
type CredentialUpdateParams struct {
	Namespace   string
	Name        string
	Version     string
	DisplayName string
	APIKey      *string
	TLS         *TLSCertificate
}

// Credential 管理上游 API Key 和入口 TLS 证书，对外只返回元数据。
type Credential struct {
	credentials *store.Credential
}

// NewCredential 创建凭据服务。
func NewCredential(credentials *store.Credential) *Credential {
	return &Credential{credentials: credentials}
}

// Create 生成稳定标识并保存受管凭据，展示名称允许重复。
func (s *Credential) Create(ctx context.Context, params CredentialCreateParams) (types.Credential, error) {
	write, err := prepareCredentialWrite(params.APIKey, params.TLS)
	if err != nil {
		return types.Credential{}, mapStoreError(err, ResourceCredential)
	}

	write.Namespace = params.Namespace
	write.Name = string(ResourceCredential) + "-" + strings.ToLower(rand.Text())
	write.DisplayName = params.DisplayName

	item, err := s.credentials.Create(ctx, write)

	return item, mapStoreError(err, ResourceCredential)
}

// Get 返回指定凭据的元数据。
func (s *Credential) Get(ctx context.Context, namespace, name string) (types.Credential, error) {
	item, err := s.credentials.Get(ctx, namespace, name)

	return item, mapStoreError(err, ResourceCredential)
}

// List 返回当前游标页及下一页游标。
func (s *Credential) List(ctx context.Context, params types.CredentialListParams) (types.Page[types.Credential], error) {
	params.PageSize = cmp.Or(params.PageSize, defaultCursorPageSize)
	page, err := s.credentials.List(ctx, params)

	return page, mapStoreError(err, ResourceCredential)
}

// Update 修改展示名称，并在提交新材料时轮换同类型凭据。
func (s *Credential) Update(ctx context.Context, params CredentialUpdateParams) (types.Credential, error) {
	var apiKey string
	if params.APIKey != nil {
		apiKey = *params.APIKey
	}

	write, err := prepareCredentialWrite(apiKey, params.TLS)
	if err != nil {
		return types.Credential{}, mapStoreError(err, ResourceCredential)
	}

	write.Namespace = params.Namespace
	write.Name = params.Name
	write.Version = params.Version
	write.DisplayName = params.DisplayName

	item, err := s.credentials.Update(ctx, write)

	return item, mapStoreError(err, ResourceCredential)
}

// Delete 删除指定凭据。
func (s *Credential) Delete(ctx context.Context, namespace, name string) error {
	return mapStoreError(s.credentials.Delete(ctx, namespace, name), ResourceCredential)
}

func prepareCredentialWrite(apiKey string, certificate *TLSCertificate) (store.CredentialWrite, error) {
	if certificate == nil {
		if apiKey == "" {
			return store.CredentialWrite{}, nil
		}

		return store.CredentialWrite{Type: types.CredentialTypeAPIKey, APIKey: apiKey}, nil
	}

	key := []byte(certificate.PrivateKey)
	chain, err := tlscert.Parse([]byte(certificate.Certificate), key)
	if err != nil {
		return store.CredentialWrite{}, fmt.Errorf("%w: %w", store.ErrInvalid, err)
	}

	return store.CredentialWrite{
		Type:       types.CredentialTypeTLS,
		TLSCertPEM: chain.PEM,
		TLSKeyPEM:  key,
	}, nil
}
