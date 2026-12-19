// Package resource 定义控制面管理的纯 Go 网关声明式资源模型、缺省值补齐与无 IO 结构校验。
//
// 本包位于 internal/controlplane 下，受 depguard 保护禁止数据面导入；
// 保持零 Web 框架、零数据库驱动与零 Kubernetes 依赖。
package resource

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"strings"
	"time"
)

// Kind 标识控制面管理的声明式资源类型。
type Kind string

const (
	KindNamespace      Kind = "Namespace"
	KindCredential     Kind = "Credential"
	KindGateway        Kind = "Gateway"
	KindBackend        Kind = "Backend"
	KindAIBackend      Kind = "AIBackend"
	KindMCPBackend     Kind = "MCPBackend"
	KindHTTPRoute      Kind = "HTTPRoute"
	KindModelRoute     Kind = "ModelRoute"
	KindMCPRoute       Kind = "MCPRoute"
	KindConsumer       Kind = "Consumer"
	KindConsumerKey    Kind = "ConsumerKey"
	KindAccountRule    Kind = "AccountRule"
	KindBlockedAccount Kind = "BlockedAccount"
	KindModelPricing   Kind = "ModelPricing"
	KindBudgetPolicy   Kind = "BudgetPolicy"
)

// ResourceMeta 保存声明式资源的定位标识、多集群/灰度实例组归属与乐观锁版本号。
type ResourceMeta struct {
	Cluster       string    `json:"cluster,omitempty"`
	InstanceGroup string    `json:"instanceGroup,omitempty"`
	Namespace     string    `json:"namespace,omitempty"`
	Name          string    `json:"name"`
	Version       int64     `json:"version,omitempty"`
	Revision      int64     `json:"revision,omitempty"`
	CreatedAt     time.Time `json:"createdAt,omitempty"`
	UpdatedAt     time.Time `json:"updatedAt,omitempty"`
}

// Namespace 声明逻辑租户与资源隔离边界。
type Namespace struct {
	Cluster   string    `json:"cluster,omitempty"`
	Name      string    `json:"name"`
	Version   int64     `json:"version,omitempty"`
	Revision  int64     `json:"revision,omitempty"`
	CreatedAt time.Time `json:"createdAt,omitempty"`
	UpdatedAt time.Time `json:"updatedAt,omitempty"`
}

// CredentialType 标识受管加密凭据的用途类型。
type CredentialType string

const (
	CredentialTypeAPIKey   CredentialType = "api_key"
	CredentialTypeTLS      CredentialType = "tls"
	CredentialTypeCABundle CredentialType = "ca_bundle"
)

// TLSMeta 保存 TLS 证书或 CA 证书束的非敏感摘要元数据，供列表页免解密展示。
type TLSMeta struct {
	Subjects  []string  `json:"subjects,omitempty"`
	Issuer    string    `json:"issuer,omitempty"`
	NotBefore time.Time `json:"notBefore,omitempty"`
	NotAfter  time.Time `json:"notAfter,omitempty"`
}

// CredentialPayload 保存凭据的明文敏感载荷，仅存在于受控内存与加密存储边界内。
type CredentialPayload struct {
	APIKey         string `json:"apiKey,omitempty"`
	CertificatePEM string `json:"certificatePem,omitempty"`
	PrivateKeyPEM  string `json:"privateKeyPem,omitempty"`
	CABundlePEM    string `json:"caBundlePem,omitempty"`
}

// Credential 统一托管上游 API Key、网关入口 TLS 证书与上游自定义 CA 证书束。
// Payload 标记 json:"-" 防止意外序列化泄露至管理日志或发布快照。
type Credential struct {
	Meta        ResourceMeta       `json:"meta"`
	DisplayName string             `json:"displayName"`
	Type        CredentialType     `json:"type"`
	KeyPrefix   string             `json:"keyPrefix,omitempty"`
	TLSMeta     *TLSMeta           `json:"tlsMeta,omitempty"`
	Payload     *CredentialPayload `json:"-"`
}

// PluginRuntime 表示插件的执行运行时分级。
type PluginRuntime string

const (
	// PluginRuntimeExtProc 表示运行在 edge 进程的官方签名内置 ext_proc 插件。
	PluginRuntimeExtProc PluginRuntime = "ext_proc"
	// PluginRuntimeWasm 表示运行在 Envoy 网关级配额沙箱内的第三方 Wasm 插件。
	PluginRuntimeWasm PluginRuntime = "wasm"
)

// PluginBinding 声明网关级或路由级的统一插件编排契约。
type PluginBinding struct {
	Name    string          `json:"name"`
	Runtime PluginRuntime   `json:"runtime,omitempty"`
	Enabled bool            `json:"enabled"`
	Config  json.RawMessage `json:"config,omitempty"`
}

// Snapshot 表示某一集群在特定配置版本下的完整只读资源快照，供 Reconciler 与 xDS 编译使用。
type Snapshot struct {
	Cluster         string
	InstanceGroup   string
	Revision        int64
	Namespaces      []Namespace
	Credentials     []Credential
	Gateways        []Gateway
	Backends        []Backend
	AIBackends      []AIBackend
	MCPBackends     []MCPBackend
	HTTPRoutes      []HTTPRoute
	ModelRoutes     []ModelRoute
	MCPRoutes       []MCPRoute
	Consumers       []Consumer
	ConsumerKeys    []ConsumerKey
	AccountRules    []AccountRule
	BlockedAccounts []BlockedAccount
	ModelPricings   []ModelPricing
	BudgetPolicies  []BudgetPolicy
}

// ValidateDNS1123Label 校验资源名、命名空间名等标准 DNS-1123 标签。
func ValidateDNS1123Label(value string) error {
	if len(value) == 0 || len(value) > 63 {
		return errors.New("must be 1 to 63 characters")
	}

	for i := 0; i < len(value); i++ {
		c := value[i]
		isAlphaNum := (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9')
		if !isAlphaNum && c != '-' {
			return fmt.Errorf("invalid character %q in DNS-1123 label", c)
		}

		if (i == 0 || i == len(value)-1) && !isAlphaNum {
			return errors.New("must start and end with an alphanumeric character")
		}
	}

	return nil
}

// ValidateHostname 校验主机名或通配符主机名格式。
func ValidateHostname(host string) error {
	if host == "" {
		return nil
	}

	if len(host) > 253 {
		return errors.New("hostname exceeds 253 characters")
	}

	if _, err := netip.ParseAddr(host); err == nil {
		return errors.New("hostname must not be an IP address")
	}

	check := host
	if strings.HasPrefix(check, "*.") {
		check = check[2:]
		if !strings.Contains(check, ".") {
			return errors.New("wildcard hostname must contain at least two labels")
		}
	}

	labels := strings.Split(check, ".")
	for _, label := range labels {
		if err := ValidateDNS1123Label(label); err != nil {
			return fmt.Errorf("invalid hostname label %q: %w", label, err)
		}
	}

	return nil
}

// ValidateAPIKeyValue 校验上游 API Key 仅包含可见 ASCII 字符且非空，支持 sk-ant-*、hf_*、带冒号凭据等格式。
func ValidateAPIKeyValue(value string) error {
	if value == "" {
		return errors.New("api key is required")
	}

	for i := 0; i < len(value); i++ {
		if value[i] < 0x21 || value[i] > 0x7E {
			return errors.New("api key must contain only printable ASCII characters without spaces")
		}
	}

	return nil
}

// ValidateNamespace 校验命名空间基础标识。
func ValidateNamespace(ns *Namespace) error {
	if ns == nil {
		return errors.New("namespace is required")
	}

	if err := ValidateDNS1123Label(ns.Name); err != nil {
		return fmt.Errorf("namespace name: %w", err)
	}

	return nil
}

// ValidateCredential 校验受管凭据的标识、类型及类型对应的敏感载荷。
func ValidateCredential(cred *Credential) error {
	if cred == nil {
		return errors.New("credential is required")
	}

	if err := ValidateDNS1123Label(cred.Meta.Namespace); err != nil {
		return fmt.Errorf("credential namespace: %w", err)
	}

	if err := ValidateDNS1123Label(cred.Meta.Name); err != nil {
		return fmt.Errorf("credential name: %w", err)
	}

	if cred.Payload == nil {
		return errors.New("credential payload is required")
	}

	switch cred.Type {
	case CredentialTypeAPIKey:
		return ValidateAPIKeyValue(cred.Payload.APIKey)
	case CredentialTypeTLS:
		if strings.TrimSpace(cred.Payload.CertificatePEM) == "" {
			return errors.New("tls credential certificatePem is required")
		}

		if strings.TrimSpace(cred.Payload.PrivateKeyPEM) == "" {
			return errors.New("tls credential privateKeyPem is required")
		}

		return nil
	case CredentialTypeCABundle:
		if strings.TrimSpace(cred.Payload.CABundlePEM) == "" {
			return errors.New("ca_bundle credential caBundlePem is required")
		}

		return nil
	default:
		return fmt.Errorf("unsupported credential type %q", cred.Type)
	}
}

func validatePlugins(plugins []PluginBinding, allowWasm bool) error {
	for i, plugin := range plugins {
		if strings.TrimSpace(plugin.Name) == "" {
			return fmt.Errorf("plugins[%d].name is required", i)
		}

		switch plugin.Runtime {
		case "", PluginRuntimeExtProc:
		case PluginRuntimeWasm:
			if !allowWasm {
				return fmt.Errorf("plugins[%d].runtime wasm is only supported at gateway level", i)
			}
		default:
			return fmt.Errorf("plugins[%d].runtime %q unsupported", i, plugin.Runtime)
		}
	}

	return nil
}
