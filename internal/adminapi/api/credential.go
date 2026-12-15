package api

import (
	"errors"
	"time"
)

const (
	// CredentialTypeAPIKey 标识上游 API Key 凭据的对外类型名。
	CredentialTypeAPIKey = "CREDENTIAL_TYPE_API_KEY"
	// CredentialTypeTLSCertificate 标识受管 TLS 证书凭据的对外类型名。
	CredentialTypeTLSCertificate = "CREDENTIAL_TYPE_TLS_CERTIFICATE"
)

// TLSCertificate 描述上传的 PEM 证书链与私钥。
type TLSCertificate struct {
	Certificate string `json:"certificate" binding:"required,max=524288"`
	PrivateKey  string `json:"privateKey" binding:"required,max=65536"`
}

// Credential 描述对外返回的受管凭据元数据，不包含任何密钥原文。
type Credential struct {
	Namespace   string     `json:"namespace"`
	Name        string     `json:"name"`
	DisplayName string     `json:"displayName"`
	Type        string     `json:"type"`
	CreateTime  *time.Time `json:"createTime"`
	Version     string     `json:"version"`
}

// CreateCredentialRequest 定义创建凭据请求体。
type CreateCredentialRequest struct {
	DisplayName    string          `json:"displayName"`
	APIKey         string          `json:"apiKey,omitempty"`
	TLSCertificate *TLSCertificate `json:"tlsCertificate,omitempty"`
}

// UpdateCredentialRequest 定义按乐观锁版本更新凭据的请求体。
type UpdateCredentialRequest struct {
	Version        string          `json:"version" binding:"required"`
	DisplayName    string          `json:"displayName"`
	APIKey         *string         `json:"apiKey,omitempty"`
	TLSCertificate *TLSCertificate `json:"tlsCertificate,omitempty"`
}

// ListCredentialsRequest 定义游标分页查询凭据的查询参数。
type ListCredentialsRequest struct {
	CursorQuery
	Type string `form:"type" binding:"omitempty,oneof=CREDENTIAL_TYPE_UNSPECIFIED CREDENTIAL_TYPE_API_KEY CREDENTIAL_TYPE_TLS_CERTIFICATE"`
}

// CredentialResponse 定义单个凭据元数据响应体。
type CredentialResponse struct {
	Credential Credential `json:"credential"`
}

// ListCredentialsResponse 定义凭据列表响应体。
type ListCredentialsResponse struct {
	Credentials   []Credential `json:"credentials"`
	NextPageToken string       `json:"nextPageToken"`
}

// Validate 校验 APIKey 与 TLSCertificate 必须且只能提供其一。
func (r *CreateCredentialRequest) Validate() error {
	if (r.APIKey != "") == (r.TLSCertificate != nil) {
		return errors.New("exactly one of apiKey or tlsCertificate is required")
	}

	return nil
}

// Validate 校验更新请求不得同时修改 APIKey 与 TLSCertificate，且传入的 APIKey 不能为空。
func (r *UpdateCredentialRequest) Validate() error {
	if (r.APIKey != nil && r.TLSCertificate != nil) || (r.APIKey != nil && *r.APIKey == "") {
		return errors.New("invalid credential update payload")
	}

	return nil
}
