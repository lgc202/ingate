package v1alpha1

import metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

// +genclient
// +resourceName=consumers
// +k8s:deepcopy-gen:interfaces=k8s.io/apimachinery/pkg/runtime.Object

// Consumer 标识同一命名空间内的下游调用方。
type Consumer struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	Spec ConsumerSpec `json:"spec"`
}

// +k8s:deepcopy-gen:interfaces=k8s.io/apimachinery/pkg/runtime.Object

// ConsumerList 保存一页调用方。
type ConsumerList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`

	Items []Consumer `json:"items"`
}

// ConsumerSpec 保存调用方的可编辑属性。
type ConsumerSpec struct {
	// DisplayName 用于控制台展示，路由与密钥通过资源名称引用调用方。
	DisplayName string `json:"displayName"`
	// RateLimit 定义该调用方跨路由共享的分布式请求限流策略；省略时不启用限流。
	RateLimit *RateLimitConfig `json:"rateLimit,omitempty"`
}
