package v1alpha1

// UpstreamSecurityPolicy 声明上游认证方式与凭据引用。
type UpstreamSecurityPolicy struct {
	Type UpstreamSecurityPolicyType `json:"type"`
	// APIKey 在 Type 为 APIKey 时必填。
	APIKey *UpstreamAPIKeyAuth `json:"apiKey,omitempty"`
}

// UpstreamSecurityPolicyType 标识访问上游服务使用的认证方式。
type UpstreamSecurityPolicyType string

const (
	// UpstreamSecurityPolicyTypeAPIKey 将 Secret 中的 API Key 写入上游请求头。
	UpstreamSecurityPolicyTypeAPIKey UpstreamSecurityPolicyType = "APIKey"
)

// UpstreamAPIKeyAuth 定义 API Key 的来源及其请求头格式。
type UpstreamAPIKeyAuth struct {
	// SecretRef 引用同一 Namespace 内保存 apiKey 的 Secret。
	SecretRef LocalSecretReference `json:"secretRef"`
	// Header 是注入凭据的 HTTP 请求头名，省略时默认 Authorization。
	Header string `json:"header,omitempty"`
	// Prefix 省略时对 Authorization 使用 "Bearer "，对其余请求头使用空串。
	Prefix *string `json:"prefix,omitempty"`
}

// LocalSecretReference 引用同一 Namespace 内的 Secret。
type LocalSecretReference struct {
	Name string `json:"name"`
}
