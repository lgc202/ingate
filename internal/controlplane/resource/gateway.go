package resource

import (
	"errors"
	"fmt"
)

// Protocol 表示 Listener 处理的应用层协议。
type Protocol string

const (
	// ProtocolHTTP 表示明文 HTTP 流量。
	ProtocolHTTP Protocol = "http"
	// ProtocolHTTPS 表示由 Envoy 终止 TLS 的 HTTP 流量。
	ProtocolHTTPS Protocol = "https"
)

// Gateway 声明网关对外提供的一组逻辑监听入口与网关级插件编排。
type Gateway struct {
	Meta        ResourceMeta    `json:"meta"`
	DisplayName string          `json:"displayName"`
	Listeners   []Listener      `json:"listeners"`
	Plugins     []PluginBinding `json:"plugins,omitempty"`
}

// Listener 定义数据面对外暴露的一个入口。
type Listener struct {
	Name     string       `json:"name"`
	Protocol Protocol     `json:"protocol"`
	Port     int32        `json:"port"`
	Hostname string       `json:"hostname,omitempty"`
	TLS      *ListenerTLS `json:"tls,omitempty"`
}

// ListenerTLS 引用同一命名空间内的 TLS 类型 Credential 配置入口 TLS 终止。
type ListenerTLS struct {
	Credential string `json:"credential"`
}

// ValidateGateway 校验 Gateway 的纯结构约束。
func ValidateGateway(gw *Gateway) error {
	if gw == nil {
		return errors.New("gateway is required")
	}

	if err := ValidateDNS1123Label(gw.Meta.Namespace); err != nil {
		return fmt.Errorf("gateway namespace: %w", err)
	}

	if err := ValidateDNS1123Label(gw.Meta.Name); err != nil {
		return fmt.Errorf("gateway name: %w", err)
	}

	if len(gw.Listeners) == 0 {
		return errors.New("gateway must define at least one listener")
	}

	seenNames := make(map[string]struct{}, len(gw.Listeners))
	for i, l := range gw.Listeners {
		if err := ValidateDNS1123Label(l.Name); err != nil {
			return fmt.Errorf("listeners[%d].name: %w", i, err)
		}

		if _, dup := seenNames[l.Name]; dup {
			return fmt.Errorf("duplicate listener name %q", l.Name)
		}

		seenNames[l.Name] = struct{}{}

		if l.Port < 1 || l.Port > 65535 {
			return fmt.Errorf("listener %q port must be between 1 and 65535", l.Name)
		}

		if err := ValidateHostname(l.Hostname); err != nil {
			return fmt.Errorf("listener %q hostname: %w", l.Name, err)
		}

		switch l.Protocol {
		case ProtocolHTTP:
			if l.TLS != nil {
				return fmt.Errorf("HTTP listener %q must not specify tls", l.Name)
			}
		case ProtocolHTTPS:
			if l.TLS == nil || l.TLS.Credential == "" {
				return fmt.Errorf("HTTPS listener %q requires tls.credential", l.Name)
			}

			if err := ValidateDNS1123Label(l.TLS.Credential); err != nil {
				return fmt.Errorf("listener %q tls.credential: %w", l.Name, err)
			}
		default:
			return fmt.Errorf("listener %q unsupported protocol %q", l.Name, l.Protocol)
		}
	}

	return validatePlugins(gw.Plugins, true)
}
