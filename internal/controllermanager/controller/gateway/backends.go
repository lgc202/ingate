package gateway

import (
	"cmp"
	"context"
	"fmt"
	"path"
	"slices"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/lgc202/ingate/internal/controllermanager/dataplane"
	"github.com/lgc202/ingate/internal/pkg/aidataplane"
	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
)

// networkBackend 是按 Backend 独立派生的只读网络结果，不携带展示名称、代次或状态。
// 保留删除标记，让 HTTP 与 AI 继续分别执行已有的后端删除语义。
type networkBackend struct {
	key       client.ObjectKey
	uid       types.UID
	endpoints []dataplane.Endpoint
	tls       *gatewayv1alpha1.BackendTLSSettings
	deleting  bool
}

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

// backendStatus 保存某一代服务的引用裁决，供回写前核对对象身份。
type backendStatus struct {
	key       client.ObjectKey
	uid       types.UID
	condition metav1.Condition
}

func compileNetworkBackend(backend *gatewayv1alpha1.Backend) *networkBackend {
	endpoints := make([]dataplane.Endpoint, len(backend.Spec.Endpoints))
	for i, endpoint := range backend.Spec.Endpoints {
		endpoints[i] = dataplane.Endpoint{Address: endpoint.Address, Port: endpoint.Port, Weight: endpoint.Weight}
	}

	// 端点顺序不参与转发语义，规范顺序使等价重排停止在这一层。
	slices.SortFunc(endpoints, func(a, b dataplane.Endpoint) int {
		if order := cmp.Compare(a.Address, b.Address); order != 0 {
			return order
		}

		if order := cmp.Compare(a.Port, b.Port); order != 0 {
			return order
		}

		return cmp.Compare(a.Weight, b.Weight)
	})

	return &networkBackend{
		key:       client.ObjectKeyFromObject(backend),
		uid:       backend.UID,
		endpoints: endpoints,
		tls:       backend.Spec.TLS.DeepCopy(),
		deleting:  !backend.DeletionTimestamp.IsZero(),
	}
}

// ResourceName 以 Namespace 和名称标识网络后端，与两路输出的网络引用保持一致。
func (b *networkBackend) ResourceName() string {
	return path.Join(b.key.Namespace, b.key.Name)
}

// httpBackend 借用按规范顺序排列的只读端点。发布器在保留端点前复制。
func (b *networkBackend) httpBackend() dataplane.Backend {
	var tls *dataplane.BackendTLSSettings
	if b.tls != nil {
		tls = &dataplane.BackendTLSSettings{SNI: b.tls.SNI}
	}

	return dataplane.Backend{Name: b.ResourceName(), Endpoints: b.endpoints, TLS: tls}
}

func (b *networkBackend) aiBackend() aidataplane.NetworkBackend {
	endpoints := make([]aidataplane.Endpoint, len(b.endpoints))
	for i, endpoint := range b.endpoints {
		endpoints[i] = aidataplane.Endpoint{Address: endpoint.Address, Port: endpoint.Port, Weight: endpoint.Weight}
	}

	var tls *aidataplane.BackendTLSSettings
	if b.tls != nil {
		tls = &aidataplane.BackendTLSSettings{
			SNI:                     b.tls.SNI,
			WellKnownCACertificates: b.tls.WellKnownCACertificates,
		}
	}

	return aidataplane.NetworkBackend{Name: b.ResourceName(), Endpoints: endpoints, TLS: tls}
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

func (r *Reconciler) reconcileBackendStatuses(ctx context.Context, snapshot publication) error {
	for _, status := range snapshot.modelStatuses {
		var backend gatewayv1alpha1.AIBackend
		if err := r.updateBackendStatus(ctx, status, &backend, &backend.Status.Conditions); err != nil {
			return fmt.Errorf("reconcile AIBackend status: %w", err)
		}
	}

	for _, status := range snapshot.mcpStatuses {
		var backend gatewayv1alpha1.MCPBackend
		if err := r.updateBackendStatus(ctx, status, &backend, &backend.Status.Conditions); err != nil {
			return fmt.Errorf("reconcile MCPBackend status: %w", err)
		}
	}

	return nil
}

func (r *Reconciler) updateBackendStatus(
	ctx context.Context,
	status backendStatus,
	backend client.Object,
	conditions *[]metav1.Condition,
) error {
	if err := r.client.Get(ctx, status.key, backend); err != nil {
		if apierrors.IsNotFound(err) {
			return nil
		}

		return fmt.Errorf("get backend %q for status: %w", status.key, err)
	}

	// 同名重建、新声明或正在删除的对象不能由旧裁决确认。
	if backend.GetUID() != status.uid || backend.GetGeneration() != status.condition.ObservedGeneration ||
		!backend.GetDeletionTimestamp().IsZero() {
		return nil
	}

	if !meta.SetStatusCondition(conditions, status.condition) {
		return nil
	}

	if err := r.client.Status().Update(ctx, backend); err != nil {
		return fmt.Errorf("update backend %q status: %w", status.key, err)
	}

	return nil
}

func resolvedBackendRefs(generation int64, network *networkBackend, auth *backendAuthentication) metav1.Condition {
	condition := metav1.Condition{
		Type:               "ResolvedRefs",
		Status:             metav1.ConditionFalse,
		ObservedGeneration: generation,
	}
	switch {
	case auth.policy.policyInvalid:
		condition.Reason = "InvalidSecurityPolicy"
		condition.Message = "upstream security policy is invalid"
	case auth.policy.hasSecurityPolicy && auth.secret == nil:
		condition.Reason = "SecretNotFound"
		condition.Message = "upstream credential Secret does not exist"
	case auth.policy.hasSecurityPolicy && !auth.secret.valid:
		condition.Reason = "InvalidSecret"
		condition.Message = "upstream credential Secret must be active and Opaque with a valid data.apiKey"
	case network == nil:
		condition.Reason = "BackendNotFound"
		condition.Message = "network Backend does not exist or is being deleted"
	default:
		condition.Status = metav1.ConditionTrue
		condition.Reason = "ResolvedRefs"
		condition.Message = "backend references resolve to usable resources"
	}

	return condition
}
