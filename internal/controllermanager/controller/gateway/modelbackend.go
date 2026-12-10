package gateway

import (
	"path"

	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/lgc202/ingate/internal/pkg/aidataplane"
	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
)

// modelBackend 是协议声明；端点由网络集合唯一拥有，不复制到每条模型匹配中。
type modelBackend struct {
	key            client.ObjectKey
	uid            types.UID
	generation     int64
	securityPolicy backendSecurityPolicy
	networkKey     client.ObjectKey
	schema         aidataplane.APISchema
	deleting       bool
}

// modelBackendBinding 记录协议与网络结果的关联；network 为 nil 表示引用暂不可用。
// 保留不可用对象而非丢弃它，路由仍可保留匹配并拒绝请求。
type modelBackendBinding struct {
	backend *modelBackend
	network *networkBackend
}

func compileModelBackend(backend *gatewayv1alpha1.AIBackend) *modelBackend {
	// 已存储的旧版本对象也沿用 API 的前缀规范化。
	schema := gatewayv1alpha1.NormalizeAISchema(backend.Spec.Schema)
	key := client.ObjectKeyFromObject(backend)

	return &modelBackend{
		key:            key,
		uid:            backend.UID,
		generation:     backend.Generation,
		securityPolicy: compileBackendSecurityPolicy(key, backend.Spec.SecurityPolicy),
		networkKey:     client.ObjectKey{Namespace: backend.Namespace, Name: backend.Spec.BackendRef.Name},
		schema:         aidataplane.APISchema{Name: aidataplane.APISchemaName(schema.Name), Prefix: schema.Prefix},
		deleting:       !backend.DeletionTimestamp.IsZero(),
	}
}

// ResourceName 以 Namespace 和名称标识协议声明。
func (b *modelBackend) ResourceName() string {
	return path.Join(b.key.Namespace, b.key.Name)
}

// ResourceName 让绑定沿用协议声明的身份，网络目标变化不改变该身份。
func (b *modelBackendBinding) ResourceName() string {
	return b.backend.ResourceName()
}
