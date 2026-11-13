package v1alpha1

import metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

// +genclient
// +resourceName=backendsecuritypolicies
// +k8s:deepcopy-gen:interfaces=k8s.io/apimachinery/pkg/runtime.Object

// BackendSecurityPolicy 声明一组模型服务的上游认证方式和凭据引用。
type BackendSecurityPolicy struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	Spec   BackendSecurityPolicySpec   `json:"spec"`
	Status BackendSecurityPolicyStatus `json:"status,omitempty"`
}

// +k8s:deepcopy-gen:interfaces=k8s.io/apimachinery/pkg/runtime.Object

// BackendSecurityPolicyList 表示上游认证策略集合。
type BackendSecurityPolicyList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`

	Items []BackendSecurityPolicy `json:"items"`
}

// BackendSecurityPolicySpec 定义认证目标和认证方式，实际密钥由 Secret 保存。
type BackendSecurityPolicySpec struct {
	// TargetRefs 引用同 Namespace 的 AIBackend；多个策略附着同一对象由 Controller 报告冲突。
	// +listType=atomic
	TargetRefs []LocalPolicyTargetReference `json:"targetRefs"`
	Type       BackendSecurityPolicyType    `json:"type"`
	// APIKey 在 Type 为 APIKey 时必填，固定读取 Secret 的 apiKey 字段。
	APIKey *BackendSecurityPolicyAPIKey `json:"apiKey,omitempty"`
}

// LocalPolicyTargetReference 使用 Gateway API 的本地策略目标引用形状。
type LocalPolicyTargetReference struct {
	Group string `json:"group"`
	Kind  string `json:"kind"`
	Name  string `json:"name"`
}

// BackendSecurityPolicyType 标识上游认证方式。
type BackendSecurityPolicyType string

const (
	// BackendSecurityPolicyTypeAPIKey 使用 Secret 中的密钥构造 Bearer 认证。
	BackendSecurityPolicyTypeAPIKey BackendSecurityPolicyType = "APIKey"
)

// BackendSecurityPolicyAPIKey 定义 Bearer 密钥的来源。
type BackendSecurityPolicyAPIKey struct {
	SecretRef LocalSecretReference `json:"secretRef"`
}

// LocalSecretReference 引用当前对象所在 Namespace 的 core/v1 Secret。
type LocalSecretReference struct {
	Name string `json:"name"`
}

// BackendSecurityPolicyStatus 保存 Controller 对策略及引用的观测结果。
type BackendSecurityPolicyStatus struct {
	// +listType=map
	// +listMapKey=type
	Conditions []metav1.Condition `json:"conditions,omitempty"`
}
