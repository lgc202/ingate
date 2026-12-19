package resource

import (
	"errors"
	"fmt"
	"net/netip"
	"strings"

	"github.com/lgc202/ingate/internal/pkg/gateway"
)

// UpstreamNetwork 定义自包含上游服务共享的网络端点与出向 TLS 配置。
type UpstreamNetwork struct {
	Endpoints []Endpoint   `json:"endpoints"`
	TLS       *UpstreamTLS `json:"tls,omitempty"`
}

// Endpoint 定义一个上游网络地址、端口及其相对流量权重。
type Endpoint struct {
	Address string `json:"address"`
	Port    int32  `json:"port"`
	Weight  int32  `json:"weight"`
}

// UpstreamTLS 定义出向 TLS 校验参数；为 nil 时使用明文 HTTP。
type UpstreamTLS struct {
	SNI                string `json:"sni,omitempty"`
	CACredential       string `json:"caCredential,omitempty"`
	InsecureSkipVerify bool   `json:"insecureSkipVerify,omitempty"`
}

// UpstreamAuthType 标识访问上游服务使用的认证方式。
type UpstreamAuthType string

const (
	UpstreamAuthTypeAPIKey UpstreamAuthType = "api_key"
)

// UpstreamAuth 定义访问上游 AI / MCP 服务使用的认证凭据与请求头格式。
type UpstreamAuth struct {
	Type       UpstreamAuthType `json:"type"`
	Credential string           `json:"credential"`
	Header     string           `json:"header,omitempty"`
	Prefix     *string          `json:"prefix,omitempty"`
}

// Backend 声明供 HTTPRoute 引用的普通 HTTP 上游服务。
type Backend struct {
	Meta        ResourceMeta `json:"meta"`
	DisplayName string       `json:"displayName"`
	UpstreamNetwork
}

// AIBackend 自包含声明一个模型上游的网络端点、TLS、协议格式与认证凭据。
type AIBackend struct {
	Meta        ResourceMeta       `json:"meta"`
	DisplayName string             `json:"displayName"`
	Provider    gateway.AIProvider `json:"provider"`
	BasePath    string             `json:"basePath,omitempty"`
	UpstreamNetwork
	Auth *UpstreamAuth `json:"auth,omitempty"`
}

// MCPBackend 自包含声明一个 MCP 上游的网络端点、TLS、服务路径与认证凭据。
type MCPBackend struct {
	Meta        ResourceMeta `json:"meta"`
	DisplayName string       `json:"displayName"`
	Path        string       `json:"path,omitempty"`
	UpstreamNetwork
	Auth *UpstreamAuth `json:"auth,omitempty"`
}

// ValidateBackend 校验普通 HTTP Backend 的端点、权重与 TLS 配置。
func ValidateBackend(b *Backend) error {
	if b == nil {
		return errors.New("backend is required")
	}

	if err := ValidateDNS1123Label(b.Meta.Namespace); err != nil {
		return fmt.Errorf("backend namespace: %w", err)
	}

	if err := ValidateDNS1123Label(b.Meta.Name); err != nil {
		return fmt.Errorf("backend name: %w", err)
	}

	return ValidateUpstreamNetwork(&b.UpstreamNetwork)
}

// ValidateAIBackend 校验自包含 AIBackend 的网络、协议与认证配置。
func ValidateAIBackend(b *AIBackend) error {
	if b == nil {
		return errors.New("ai backend is required")
	}

	if err := ValidateDNS1123Label(b.Meta.Namespace); err != nil {
		return fmt.Errorf("ai backend namespace: %w", err)
	}

	if err := ValidateDNS1123Label(b.Meta.Name); err != nil {
		return fmt.Errorf("ai backend name: %w", err)
	}

	switch b.Provider {
	case gateway.AIProviderOpenAI, gateway.AIProviderAnthropic:
	default:
		return fmt.Errorf("unsupported AI provider %q", b.Provider)
	}

	if b.BasePath != "" && !strings.HasPrefix(b.BasePath, "/") {
		return errors.New("basePath must start with /")
	}

	if err := ValidateUpstreamNetwork(&b.UpstreamNetwork); err != nil {
		return err
	}

	return validateUpstreamAuth(b.Auth)
}

// ValidateMCPBackend 校验自包含 MCPBackend 的网络、路径与认证配置。
func ValidateMCPBackend(b *MCPBackend) error {
	if b == nil {
		return errors.New("mcp backend is required")
	}

	if err := ValidateDNS1123Label(b.Meta.Namespace); err != nil {
		return fmt.Errorf("mcp backend namespace: %w", err)
	}

	if err := ValidateDNS1123Label(b.Meta.Name); err != nil {
		return fmt.Errorf("mcp backend name: %w", err)
	}

	if b.Path != "" && !strings.HasPrefix(b.Path, "/") {
		return errors.New("mcp backend path must start with /")
	}

	if err := ValidateUpstreamNetwork(&b.UpstreamNetwork); err != nil {
		return err
	}

	return validateUpstreamAuth(b.Auth)
}

// ValidateUpstreamNetwork 校验上游网络端点列表、去重与 TLS 参数。
func ValidateUpstreamNetwork(net *UpstreamNetwork) error {
	if net == nil || len(net.Endpoints) == 0 {
		return errors.New("must define at least one endpoint")
	}

	seen := make(map[string]struct{}, len(net.Endpoints))
	for i, ep := range net.Endpoints {
		if err := validateEndpointAddress(ep.Address); err != nil {
			return fmt.Errorf("endpoints[%d].address: %w", i, err)
		}

		if ep.Port < 1 || ep.Port > 65535 {
			return fmt.Errorf("endpoints[%d].port must be between 1 and 65535", i)
		}

		if ep.Weight < 1 || ep.Weight > 1000 {
			return fmt.Errorf("endpoints[%d].weight must be between 1 and 1000", i)
		}

		key := fmt.Sprintf("%s:%d", strings.ToLower(ep.Address), ep.Port)
		if _, dup := seen[key]; dup {
			return fmt.Errorf("duplicate endpoint %s", key)
		}

		seen[key] = struct{}{}
	}

	if net.TLS != nil {
		if net.TLS.SNI != "" {
			if err := ValidateHostname(net.TLS.SNI); err != nil {
				return fmt.Errorf("tls.sni: %w", err)
			}
		} else if !net.TLS.InsecureSkipVerify && deriveSingleDNSHost(net.Endpoints) == "" {
			return errors.New("tls.sni is required when endpoints do not share a single DNS hostname")
		}

		if net.TLS.CACredential != "" {
			if err := ValidateDNS1123Label(net.TLS.CACredential); err != nil {
				return fmt.Errorf("tls.caCredential: %w", err)
			}
		}
	}

	return nil
}

// EffectiveSNI 返回显式配置或由单一域名端点自动推导的 TLS SNI。
func (n *UpstreamNetwork) EffectiveSNI() string {
	if n == nil || n.TLS == nil {
		return ""
	}

	if n.TLS.SNI != "" {
		return n.TLS.SNI
	}

	return deriveSingleDNSHost(n.Endpoints)
}

func deriveSingleDNSHost(endpoints []Endpoint) string {
	if len(endpoints) == 0 {
		return ""
	}

	var host string
	for _, ep := range endpoints {
		if _, err := netip.ParseAddr(ep.Address); err == nil {
			return ""
		}

		lower := strings.ToLower(ep.Address)
		if host == "" {
			host = lower
		} else if host != lower {
			return ""
		}
	}

	return host
}

func validateEndpointAddress(address string) error {
	if address == "" {
		return errors.New("address is required")
	}

	if _, err := netip.ParseAddr(address); err == nil {
		return nil
	}

	return ValidateHostname(address)
}

func validateUpstreamAuth(auth *UpstreamAuth) error {
	if auth == nil {
		return nil
	}

	if auth.Type != "" && auth.Type != UpstreamAuthTypeAPIKey {
		return fmt.Errorf("unsupported auth type %q", auth.Type)
	}

	if err := ValidateDNS1123Label(auth.Credential); err != nil {
		return fmt.Errorf("auth.credential: %w", err)
	}

	return nil
}
