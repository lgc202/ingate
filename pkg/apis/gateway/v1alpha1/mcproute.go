package v1alpha1

import metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

// +genclient
// +resourceName=mcproutes
// +k8s:deepcopy-gen:interfaces=k8s.io/apimachinery/pkg/runtime.Object

// MCPRoute 声明 Gateway 的 MCP 入口、一个或多个 MCPBackend 及调用方访问权限。
type MCPRoute struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	Spec   MCPRouteSpec   `json:"spec"`
	Status MCPRouteStatus `json:"status,omitempty"`
}

// +k8s:deepcopy-gen:interfaces=k8s.io/apimachinery/pkg/runtime.Object

// MCPRouteList 表示 MCPRoute 集合。
type MCPRouteList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`

	Items []MCPRoute `json:"items"`
}

// MCPRouteSpec 定义 MCP 入口的父引用、路径、后端及访问权限。
type MCPRouteSpec struct {
	// DisplayName 是可修改且允许重复的展示名称，不作为资源引用依据。
	DisplayName string `json:"displayName,omitempty"`
	// +listType=atomic
	ParentRefs []ParentReference `json:"parentRefs"`
	// Path 是入口绝对路径；省略时默认 /mcp，显式空值无效。
	Path *string `json:"path,omitempty"`
	// BackendRefs 按声明顺序引用 1 到 16 个 MCPBackend。
	// +listType=atomic
	BackendRefs []MCPBackendReference `json:"backendRefs"`
	// Authentication 省略时允许公开访问。
	Authentication *MCPRouteAuthentication `json:"authentication,omitempty"`
	// RateLimit 定义该路由的分布式请求限流策略；省略时不启用限流。
	RateLimit *RateLimitConfig `json:"rateLimit,omitempty"`
}

// MCPRouteAuthentication 声明下游调用方鉴权及路由授权。
type MCPRouteAuthentication struct {
	Mode ClientAuthMode `json:"mode"`
	// Grants 保存 Required 模式下各调用方的授权。空名单拒绝所有请求。
	// +listType=atomic
	Grants []MCPRouteGrant `json:"grants,omitempty"`
}

// MCPRouteGrant 引用同命名空间的调用方。
type MCPRouteGrant struct {
	ConsumerName string `json:"consumerName"`
	// Tools 是允许调用的对外暴露工具名。省略时授权整条路由。
	// +listType=atomic
	Tools []string `json:"tools,omitempty"`
}

// MCPBackendReference 引用同一命名空间内的 MCPBackend，并声明该路由暴露的工具。
type MCPBackendReference struct {
	// Name 是 MCPBackend 在所属命名空间内的稳定名称。
	Name string `json:"name"`
	// ToolPrefix 将工具暴露为 <toolPrefix>__<upstreamToolName>。
	// 每个引用都必须配置前缀，在同一路由内唯一。
	ToolPrefix string `json:"toolPrefix"`
	// Tools 是路由级工具白名单，填写上游原始工具名。省略或为空时暴露该后端的全部工具。
	// +listType=atomic
	Tools []string `json:"tools,omitempty"`
}

// MCPRouteStatus 保存协调器的父级观测结果，不由资源写入操作填充。
type MCPRouteStatus struct {
	// +listType=atomic
	Parents []RouteParentStatus `json:"parents,omitempty"`
}
