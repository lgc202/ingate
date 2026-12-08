package v1alpha1

import metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

// +genclient
// +resourceName=mcpbackends
// +k8s:deepcopy-gen:interfaces=k8s.io/apimachinery/pkg/runtime.Object

// MCPBackend 为 Backend 声明 MCP 服务的上游路径与认证方式。
type MCPBackend struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	Spec   MCPBackendSpec   `json:"spec"`
	Status MCPBackendStatus `json:"status,omitempty"`
}

// +k8s:deepcopy-gen:interfaces=k8s.io/apimachinery/pkg/runtime.Object

// MCPBackendList 表示 MCPBackend 集合。
type MCPBackendList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`

	Items []MCPBackend `json:"items"`
}

// MCPBackendSpec 定义 MCP 服务的期望访问契约。
type MCPBackendSpec struct {
	// DisplayName 是可修改且允许重复的展示名称，不作为资源引用依据。
	DisplayName string `json:"displayName,omitempty"`
	// BackendRef 引用同一 Namespace 内的 Backend，网络目标由该资源维护。
	BackendRef BackendReference `json:"backendRef"`
	// Path 是上游 MCP 绝对路径。省略时默认 /mcp，显式空值无效，保留尾斜杠。
	Path *string `json:"path,omitempty"`
	// SecurityPolicy 配置访问上游时使用的认证方式，省略时不注入凭据。
	SecurityPolicy *UpstreamSecurityPolicy `json:"securityPolicy,omitempty"`
}

// MCPBackendStatus 保存协调器的观测结果，不由资源写入操作填充。
type MCPBackendStatus struct {
	// +listType=map
	// +listMapKey=type
	Conditions []metav1.Condition `json:"conditions,omitempty"`
}
