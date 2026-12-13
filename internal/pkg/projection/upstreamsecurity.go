package projection

// UpstreamSecurityPolicy 保存上游认证类型及引用元数据。
type UpstreamSecurityPolicy struct {
	Type   string              `json:"type"`
	APIKey *UpstreamAPIKeyAuth `json:"apiKey,omitempty"`
}

// UpstreamAPIKeyAuth 保存同空间 Secret 引用及请求头格式。
type UpstreamAPIKeyAuth struct {
	SecretName string  `json:"secretName"`
	Header     string  `json:"header,omitempty"`
	Prefix     *string `json:"prefix,omitempty"`
}
