package gateway

import (
	"path"

	"istio.io/istio/pkg/kube/krt"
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
	prefix := backend.Spec.Schema.Prefix
	if backend.Spec.Schema.Name == gatewayv1alpha1.APISchemaOpenAI && prefix == "" {
		prefix = "/v1"
	}

	key := client.ObjectKeyFromObject(backend)

	return &modelBackend{
		key:            key,
		uid:            backend.UID,
		generation:     backend.Generation,
		securityPolicy: compileBackendSecurityPolicy(key, backend.Spec.SecurityPolicy),
		networkKey:     client.ObjectKey{Namespace: backend.Namespace, Name: backend.Spec.BackendRef.Name},
		schema:         aidataplane.APISchema{Name: aidataplane.APISchemaName(backend.Spec.Schema.Name), Prefix: prefix},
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

func (b *modelBackendBinding) forwarding() backendForwarding {
	if b.network == nil || b.backend.securityPolicy.policyInvalid {
		return backendForwarding{}
	}

	return backendForwarding{networkKey: b.backend.networkKey, schema: b.backend.schema}
}

func bindModelBackend(
	ctx krt.HandlerContext,
	backend *modelBackend,
	networks krt.Collection[*networkBackend],
) *modelBackendBinding {
	return &modelBackendBinding{
		backend: backend,
		network: fetchBackendNetwork(ctx, backend.networkKey, backend.deleting, networks),
	}
}

func fetchBackendNetwork(
	ctx krt.HandlerContext,
	key client.ObjectKey,
	deleting bool,
	networks krt.Collection[*networkBackend],
) *networkBackend {
	if deleting {
		return nil
	}

	// 缺失时也记录查询，Backend 创建或同名重建后可以恢复引用。
	network := krt.FetchOne(ctx, networks, krt.FilterKey(path.Join(key.Namespace, key.Name)))
	if network == nil || (*network).deleting {
		return nil
	}

	return *network
}
