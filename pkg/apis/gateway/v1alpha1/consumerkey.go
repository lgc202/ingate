package v1alpha1

import metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

// +genclient
// +resourceName=consumerkeys
// +k8s:deepcopy-gen:interfaces=k8s.io/apimachinery/pkg/runtime.Object

// ConsumerKey 声明签发给下游调用方的虚拟 API Key 哈希及模型访问权限，不保存明文密钥。
type ConsumerKey struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	Spec ConsumerKeySpec `json:"spec"`
}

// +k8s:deepcopy-gen:interfaces=k8s.io/apimachinery/pkg/runtime.Object

// ConsumerKeyList 表示下游调用方虚拟 API Key 集合。
type ConsumerKeyList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`

	Items []ConsumerKey `json:"items"`
}

// ConsumerKeySpec 定义虚拟 API Key 的不可变身份哈希与可编辑访问控制属性。
type ConsumerKeySpec struct {
	// DisplayName 是可修改且允许重复的展示名称。
	DisplayName string `json:"displayName,omitempty"`
	// KeyPrefix 是创建时记录的脱敏前缀，仅用于界面辨认，创建后不可变。
	KeyPrefix string `json:"keyPrefix"`
	// KeyHash 是完整虚拟 Key 原文的不可逆 SHA-256 摘要，创建后不可变。
	KeyHash string `json:"keyHash"`
	// Enabled 控制该虚拟 Key 是否下发到数据面参与鉴权。
	Enabled bool `json:"enabled"`
	// AllowedModels 限制允许调用的客户端模型名；为空表示不限同空间内受保护模型。
	// +listType=atomic
	AllowedModels []string `json:"allowedModels,omitempty"`
	// ExpiresAt 为空表示永不过期；非空时由数据面按 UTC 时钟实时校验。
	ExpiresAt *metav1.Time `json:"expiresAt,omitempty"`
}
