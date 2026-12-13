package types

import "time"

const (
	// CredentialTypeAPIKey 标识上游 Bearer API Key 凭据。
	CredentialTypeAPIKey = "api-key"
	// CredentialTypeTLS 标识由控制台管理的 TLS 证书。
	CredentialTypeTLS = "tls"
)

// Credential 保存凭据元数据，不含密文。
type Credential struct {
	Namespace   string
	Name        string
	DisplayName string
	CreateTime  time.Time
	Version     string
	Type        string
}

// CredentialListParams 保存凭据游标分页与类型筛选参数。
type CredentialListParams struct {
	Namespace string
	PageSize  int32
	PageToken string
	Type      string
}

// ConsumerKey 保存下游调用密钥元数据，不含明文或哈希。
type ConsumerKey struct {
	Namespace    string
	Name         string
	DisplayName  string
	KeyPrefix    string
	Disabled     bool
	ConsumerName string
	ExpiresAt    *time.Time
	CreateTime   time.Time
	Version      string
}

// ConsumerKeyListParams 保存调用密钥游标分页与调用方筛选参数。
type ConsumerKeyListParams struct {
	Namespace    string
	PageSize     int32
	PageToken    string
	ConsumerName string
}
