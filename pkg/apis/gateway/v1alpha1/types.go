package v1alpha1

import metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

// +genclient
// +k8s:deepcopy-gen:interfaces=k8s.io/apimachinery/pkg/runtime.Object

// Gateway 声明网关对外提供的一组逻辑监听入口。
type Gateway struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	Spec   GatewaySpec   `json:"spec"`
	Status GatewayStatus `json:"status,omitempty"`
}

// +k8s:deepcopy-gen:interfaces=k8s.io/apimachinery/pkg/runtime.Object

// GatewayList 表示 Gateway 集合。
type GatewayList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`

	Items []Gateway `json:"items"`
}

// GatewaySpec 定义 Gateway 的期望状态。
type GatewaySpec struct {
	// DisplayName 是供人阅读的名称，不作为资源引用或流量匹配依据。
	DisplayName string `json:"displayName,omitempty"`
	// +listType=atomic
	Listeners []Listener `json:"listeners"`
}

// Listener 定义数据面对外暴露的一个入口。
type Listener struct {
	Name     string             `json:"name"`
	Protocol Protocol           `json:"protocol"`
	Port     int32              `json:"port"`
	Hostname string             `json:"hostname,omitempty"`
	TLS      *ListenerTLSConfig `json:"tls,omitempty"`
}

// ListenerTLSConfig 按 Gateway API 的证书引用配置入口 TLS 终止。
type ListenerTLSConfig struct {
	// +listType=atomic
	CertificateRefs []SecretObjectReference `json:"certificateRefs"`
}

// SecretObjectReference 引用 Listener 所在命名空间的原生 Secret。
type SecretObjectReference struct {
	Name string `json:"name"`
}

// Protocol 表示 Listener 处理的应用层协议。
type Protocol string

const (
	// ProtocolHTTP 表示明文 HTTP 流量。
	ProtocolHTTP Protocol = "HTTP"
	// ProtocolHTTPS 表示由 Envoy 终止 TLS 的 HTTP 流量。
	ProtocolHTTPS Protocol = "HTTPS"
)

// ConditionAccepted 表示 Controller 是否把资源接纳进共享数据面配置。
// 它不表示 Envoy 已确认或开始承载流量。
const ConditionAccepted = "Accepted"

// GatewayStatus 保存 Controller 对 Gateway 的观测结果。
type GatewayStatus struct {
	// +listType=map
	// +listMapKey=type
	Conditions []metav1.Condition `json:"conditions,omitempty"`
}
