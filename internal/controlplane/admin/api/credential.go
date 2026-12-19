package api

import (
	"errors"
	"strings"
	"time"

	"github.com/lgc202/ingate/internal/controlplane/resource"
)

// Credential 描述对外返回的受管凭据元数据，不包含任何密钥原文。
type Credential struct {
	Namespace   string                  `json:"namespace"`
	Name        string                  `json:"name"`
	DisplayName string                  `json:"displayName"`
	Type        resource.CredentialType `json:"type"`
	KeyPrefix   string                  `json:"keyPrefix,omitempty"`
	TLSMeta     *resource.TLSMeta       `json:"tlsMeta,omitempty"`
	Version     int64                   `json:"version"`
	CreatedAt   *time.Time              `json:"createdAt"`
	UpdatedAt   *time.Time              `json:"updatedAt,omitempty"`
}

// CreateCredentialRequest 定义创建受管凭据请求体。
type CreateCredentialRequest struct {
	Name           string                  `json:"name,omitempty"`
	DisplayName    string                  `json:"displayName"`
	Type           resource.CredentialType `json:"type" binding:"required,oneof=api_key tls ca_bundle"`
	APIKey         string                  `json:"apiKey,omitempty"`
	CertificatePEM string                  `json:"certificatePem,omitempty"`
	PrivateKeyPEM  string                  `json:"privateKeyPem,omitempty"`
	CABundlePEM    string                  `json:"caBundlePem,omitempty"`
}

// UpdateCredentialRequest 定义按乐观锁版本更新受管凭据的请求体（载荷字段留空时仅修改展示名）。
type UpdateCredentialRequest struct {
	Version        int64   `json:"version" binding:"required,min=1"`
	DisplayName    string  `json:"displayName"`
	APIKey         *string `json:"apiKey,omitempty"`
	CertificatePEM *string `json:"certificatePem,omitempty"`
	PrivateKeyPEM  *string `json:"privateKeyPem,omitempty"`
	CABundlePEM    *string `json:"caBundlePem,omitempty"`
}

// ListCredentialsRequest 定义分页与类型筛选查询受管凭据的查询参数。
type ListCredentialsRequest struct {
	PageQuery
	Type string `form:"type" binding:"omitempty,oneof=api_key tls ca_bundle"`
}

// Validate 校验创建凭据请求中与类型对应的必填载荷字段。
func (r *CreateCredentialRequest) Validate() error {
	switch r.Type {
	case resource.CredentialTypeAPIKey:
		if r.CertificatePEM != "" || r.PrivateKeyPEM != "" || r.CABundlePEM != "" {
			return errors.New("api_key credential must not include tls or caBundle fields")
		}

		return resource.ValidateAPIKeyValue(r.APIKey)
	case resource.CredentialTypeTLS:
		if r.APIKey != "" || r.CABundlePEM != "" {
			return errors.New("tls credential must not include apiKey or caBundle fields")
		}

		if strings.TrimSpace(r.CertificatePEM) == "" || strings.TrimSpace(r.PrivateKeyPEM) == "" {
			return errors.New("tls credential requires certificatePem and privateKeyPem")
		}

		return nil
	case resource.CredentialTypeCABundle:
		if r.APIKey != "" || r.CertificatePEM != "" || r.PrivateKeyPEM != "" {
			return errors.New("ca_bundle credential must not include apiKey or tls fields")
		}

		if strings.TrimSpace(r.CABundlePEM) == "" {
			return errors.New("ca_bundle credential requires caBundlePem")
		}

		return nil
	default:
		return errors.New("unsupported credential type")
	}
}

// Validate 校验更新凭据请求不得混用多种载荷类型且传入载荷非空。
func (r *UpdateCredentialRequest) Validate() error {
	hasAPIKey := r.APIKey != nil
	hasTLS := r.CertificatePEM != nil || r.PrivateKeyPEM != nil
	hasCA := r.CABundlePEM != nil

	count := 0
	if hasAPIKey {
		count++
	}

	if hasTLS {
		count++
	}

	if hasCA {
		count++
	}

	if count > 1 {
		return errors.New("cannot update multiple credential payload types simultaneously")
	}

	if hasAPIKey {
		return resource.ValidateAPIKeyValue(*r.APIKey)
	}

	if hasTLS {
		if r.CertificatePEM == nil || r.PrivateKeyPEM == nil ||
			strings.TrimSpace(*r.CertificatePEM) == "" || strings.TrimSpace(*r.PrivateKeyPEM) == "" {
			return errors.New("tls rotation requires both certificatePem and privateKeyPem")
		}
	}

	if hasCA && strings.TrimSpace(*r.CABundlePEM) == "" {
		return errors.New("caBundlePem must not be empty")
	}

	return nil
}
