package service

import (
	"context"
	"fmt"

	"github.com/lgc202/ingate/internal/controlplane/resource"
	"github.com/lgc202/ingate/internal/controlplane/store/configstore"
	"github.com/lgc202/ingate/internal/pkg/gateway"
	"github.com/lgc202/ingate/internal/pkg/tlscert"
)

// CredentialCreateParams 保存创建受管凭据的可写字段。
type CredentialCreateParams struct {
	Namespace      string
	Name           string
	DisplayName    string
	Type           resource.CredentialType
	APIKey         string
	CertificatePEM string
	PrivateKeyPEM  string
	CABundlePEM    string
}

// CredentialUpdateParams 中载荷指针全为 nil 时仅修改展示名并保留既有密文。
type CredentialUpdateParams struct {
	Namespace      string
	Name           string
	Version        int64
	DisplayName    string
	APIKey         *string
	CertificatePEM *string
	PrivateKeyPEM  *string
	CABundlePEM    *string
}

// Credential 管理上游 API Key、入口 TLS 证书与上游 CA 证书束（对外仅返回元数据，零明文泄露）。
type Credential struct {
	config   *configstore.Store
	cluster  string
	readOnly bool
}

// NewCredential 创建受管凭据服务。
func NewCredential(config *configstore.Store, cluster string, readOnly bool) *Credential {
	return &Credential{
		config:   config,
		cluster:  gateway.NormalizeCluster(cluster),
		readOnly: readOnly,
	}
}

// Create 校验、提取非敏感摘要并加密保存受管凭据。
func (s *Credential) Create(ctx context.Context, params CredentialCreateParams) (resource.Credential, error) {
	if s.readOnly {
		return resource.Credential{}, mapStoreError(errReadOnly, ResourceCredential)
	}

	name, err := resolveResourceName(params.Name, ResourceCredential)
	if err != nil {
		return resource.Credential{}, mapStoreError(err, ResourceCredential)
	}

	payload, keyPrefix, tlsMeta, err := prepareCredentialPayload(
		params.Type, params.APIKey, params.CertificatePEM, params.PrivateKeyPEM, params.CABundlePEM,
	)
	if err != nil {
		return resource.Credential{}, mapStoreError(err, ResourceCredential)
	}

	cred := resource.Credential{
		Meta: resource.ResourceMeta{
			Cluster:   s.cluster,
			Namespace: params.Namespace,
			Name:      name,
		},
		DisplayName: params.DisplayName,
		Type:        params.Type,
		KeyPrefix:   keyPrefix,
		TLSMeta:     tlsMeta,
		Payload:     payload,
	}
	if err := resource.ValidateCredential(&cred); err != nil {
		return resource.Credential{}, mapStoreError(fmt.Errorf("%w: %w", errInvalidSpec, err), ResourceCredential)
	}

	saved, err := s.config.CreateCredential(ctx, cred)
	if err != nil {
		return resource.Credential{}, mapStoreError(err, ResourceCredential)
	}

	return saved, nil
}

// Get 返回指定凭据的非敏感元数据（不触发解密）。
func (s *Credential) Get(ctx context.Context, namespace, name string) (resource.Credential, error) {
	cred, err := s.config.GetCredentialMeta(ctx, s.cluster, namespace, name)
	if err != nil {
		return resource.Credential{}, mapStoreError(err, ResourceCredential)
	}

	return cred, nil
}

// List 按类型与关键词分页列出受管凭据元数据（零解密）。
func (s *Credential) List(ctx context.Context, params ListParams) (Page[resource.Credential], error) {
	params = params.WithDefaultPagination()
	rows, total, err := s.config.ListCredentials(ctx, params.Namespace, configstore.ListParams{
		Cluster:  s.cluster,
		Query:    params.Query,
		Page:     params.Page,
		PageSize: params.PageSize,
		Type:     params.Type,
	})
	if err != nil {
		return Page[resource.Credential]{}, mapStoreError(err, ResourceCredential)
	}

	return Page[resource.Credential]{
		Items:    rows,
		Total:    total,
		Page:     params.Page,
		PageSize: params.PageSize,
	}, nil
}

// Update 按乐观锁版本更新展示名，并在提交新载荷时同类型轮换凭据。
func (s *Credential) Update(ctx context.Context, params CredentialUpdateParams) (resource.Credential, error) {
	if s.readOnly {
		return resource.Credential{}, mapStoreError(errReadOnly, ResourceCredential)
	}

	if params.Version <= 0 {
		return resource.Credential{}, mapStoreError(fmt.Errorf("%w: version must be positive", errInvalidSpec), ResourceCredential)
	}

	existing, err := s.config.GetCredentialMeta(ctx, s.cluster, params.Namespace, params.Name)
	if err != nil {
		return resource.Credential{}, mapStoreError(err, ResourceCredential)
	}

	update := resource.Credential{
		Meta: resource.ResourceMeta{
			Cluster:   s.cluster,
			Namespace: params.Namespace,
			Name:      params.Name,
			Version:   params.Version,
		},
		DisplayName: params.DisplayName,
		Type:        existing.Type,
	}

	hasRotation := params.APIKey != nil || params.CertificatePEM != nil || params.PrivateKeyPEM != nil || params.CABundlePEM != nil
	if hasRotation {
		var apiKey, certPEM, keyPEM, caPEM string
		if params.APIKey != nil {
			if existing.Type != resource.CredentialTypeAPIKey {
				return resource.Credential{}, mapStoreError(fmt.Errorf("%w: credential type cannot be changed", errInvalidSpec), ResourceCredential)
			}

			apiKey = *params.APIKey
		}

		if params.CertificatePEM != nil || params.PrivateKeyPEM != nil {
			if existing.Type != resource.CredentialTypeTLS {
				return resource.Credential{}, mapStoreError(fmt.Errorf("%w: credential type cannot be changed", errInvalidSpec), ResourceCredential)
			}

			if params.CertificatePEM != nil {
				certPEM = *params.CertificatePEM
			}

			if params.PrivateKeyPEM != nil {
				keyPEM = *params.PrivateKeyPEM
			}
		}

		if params.CABundlePEM != nil {
			if existing.Type != resource.CredentialTypeCABundle {
				return resource.Credential{}, mapStoreError(fmt.Errorf("%w: credential type cannot be changed", errInvalidSpec), ResourceCredential)
			}

			caPEM = *params.CABundlePEM
		}

		payload, keyPrefix, tlsMeta, prepErr := prepareCredentialPayload(existing.Type, apiKey, certPEM, keyPEM, caPEM)
		if prepErr != nil {
			return resource.Credential{}, mapStoreError(prepErr, ResourceCredential)
		}

		update.Payload = payload
		update.KeyPrefix = keyPrefix
		update.TLSMeta = tlsMeta
	}

	saved, err := s.config.UpdateCredential(ctx, update)
	if err != nil {
		return resource.Credential{}, mapStoreError(err, ResourceCredential)
	}

	return saved, nil
}

// Delete 校验引用完整性后删除受管凭据；若仍被网关或上游引用返回 409 Conflict。
func (s *Credential) Delete(ctx context.Context, namespace, name string) error {
	if s.readOnly {
		return mapStoreError(errReadOnly, ResourceCredential)
	}

	return mapStoreError(s.config.DeleteCredential(ctx, s.cluster, namespace, name), ResourceCredential)
}

func prepareCredentialPayload(
	credType resource.CredentialType,
	apiKey, certPEM, keyPEM, caPEM string,
) (*resource.CredentialPayload, string, *resource.TLSMeta, error) {
	switch credType {
	case resource.CredentialTypeAPIKey:
		if err := resource.ValidateAPIKeyValue(apiKey); err != nil {
			return nil, "", nil, fmt.Errorf("%w: %w", errInvalidSpec, err)
		}

		return &resource.CredentialPayload{APIKey: apiKey}, extractAPIKeyPrefix(apiKey), nil, nil
	case resource.CredentialTypeTLS:
		chain, err := tlscert.Parse([]byte(certPEM), []byte(keyPEM))
		if err != nil {
			return nil, "", nil, fmt.Errorf("%w: %w", errInvalidSpec, err)
		}

		return &resource.CredentialPayload{
			CertificatePEM: string(chain.PEM),
			PrivateKeyPEM:  keyPEM,
		}, "", buildTLSMeta(chain), nil
	case resource.CredentialTypeCABundle:
		chain, err := tlscert.ParseCABundle([]byte(caPEM))
		if err != nil {
			return nil, "", nil, fmt.Errorf("%w: %w", errInvalidSpec, err)
		}

		return &resource.CredentialPayload{
			CABundlePEM: string(chain.PEM),
		}, "", buildTLSMeta(chain), nil
	default:
		return nil, "", nil, fmt.Errorf("%w: unsupported credential type %q", errInvalidSpec, credType)
	}
}

func buildTLSMeta(chain tlscert.Chain) *resource.TLSMeta {
	if chain.Leaf == nil {
		return nil
	}

	subjects := append([]string(nil), chain.Leaf.DNSNames...)
	if len(subjects) == 0 && chain.Leaf.Subject.CommonName != "" {
		subjects = []string{chain.Leaf.Subject.CommonName}
	}

	return &resource.TLSMeta{
		Subjects:  subjects,
		Issuer:    chain.Leaf.Issuer.CommonName,
		NotBefore: chain.NotBefore.UTC(),
		NotAfter:  chain.NotAfter.UTC(),
	}
}

func extractAPIKeyPrefix(key string) string {
	if len(key) <= 4 {
		return key
	}

	if len(key) >= 8 {
		return key[:8]
	}

	return key[:4]
}
