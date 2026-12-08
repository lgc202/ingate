package gateway

import (
	"path"

	"istio.io/istio/pkg/kube/krt"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"

	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
)

// mcpBackend 保存可由多个 MCPRoute 复用的上游路径与认证声明。
type mcpBackend struct {
	key            client.ObjectKey
	uid            types.UID
	generation     int64
	networkKey     client.ObjectKey
	path           string
	securityPolicy backendSecurityPolicy
	deleting       bool
}

// mcpBackendBinding 保留不可用关联，使已匹配的路由可以拒绝转发。
type mcpBackendBinding struct {
	backend *mcpBackend
	network *networkBackend
}

func compileMCPBackend(backend *gatewayv1alpha1.MCPBackend) *mcpBackend {
	key := client.ObjectKeyFromObject(backend)

	return &mcpBackend{
		key:            key,
		uid:            backend.UID,
		generation:     backend.Generation,
		networkKey:     client.ObjectKey{Namespace: backend.Namespace, Name: backend.Spec.BackendRef.Name},
		path:           ptr.Deref(backend.Spec.Path, "/mcp"),
		securityPolicy: compileBackendSecurityPolicy(key, backend.Spec.SecurityPolicy),
		deleting:       !backend.DeletionTimestamp.IsZero(),
	}
}

// ResourceName 以同空间的资源名称标识 MCP 服务。
func (b *mcpBackend) ResourceName() string {
	return path.Join(b.key.Namespace, b.key.Name)
}

// ResourceName 沿用 MCP 服务的身份，网络目标变化不改变该身份。
func (b *mcpBackendBinding) ResourceName() string {
	return b.backend.ResourceName()
}

func (b *mcpBackendBinding) forwarding() backendForwarding {
	if b.network == nil || b.backend.securityPolicy.policyInvalid {
		return backendForwarding{}
	}

	return backendForwarding{networkKey: b.backend.networkKey, path: b.backend.path}
}

func bindMCPBackend(
	ctx krt.HandlerContext,
	backend *mcpBackend,
	networks krt.Collection[*networkBackend],
) *mcpBackendBinding {
	return &mcpBackendBinding{
		backend: backend,
		network: fetchBackendNetwork(ctx, backend.networkKey, backend.deleting, networks),
	}
}
