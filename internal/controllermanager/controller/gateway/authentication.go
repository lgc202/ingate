package gateway

import (
	"context"
	"fmt"
	"path"

	"istio.io/istio/pkg/kube/krt"
	"k8s.io/apimachinery/pkg/util/validation/field"
	"k8s.io/client-go/util/workqueue"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	"github.com/lgc202/ingate/pkg/apis/gateway"
	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
	"github.com/lgc202/ingate/pkg/apis/gateway/validation"
)

// backendSecurityPolicy 保存认证元数据。非空策略校验失败时禁止转发。
type backendSecurityPolicy struct {
	authRef           string
	authHeader        string
	authPrefix        string
	secretKey         string
	hasSecurityPolicy bool
	policyInvalid     bool
}

// backendAuthentication 记录一个服务直接引用的凭据。Secret 轮转不改变关联键。
type backendAuthentication struct {
	name   string
	policy backendSecurityPolicy
	secret *credentialSecret
}

// ResourceName 用同空间的服务名称关联认证裁决。
func (a *backendAuthentication) ResourceName() string {
	return a.name
}

func (s *compilationSource) registerAuthentications(
	ctx context.Context,
	queue workqueue.TypedRateLimitingInterface[reconcile.Request],
) {
	s.authentications = krt.NewPointerCollection(s.aiBackends.projected,
		func(ctx krt.HandlerContext, backend *modelBackend) *backendAuthentication {
			return s.compileBackendAuthentication(ctx, backend.ResourceName(), backend.securityPolicy, backend.deleting)
		}, krt.WithStop(ctx.Done()), krt.WithName("gateway/model-authentications"))
	s.authSync = watchCompilation(s.authentications, queue)

	s.mcpAuthentications = krt.NewPointerCollection(s.mcpBackends.projected,
		func(ctx krt.HandlerContext, backend *mcpBackend) *backendAuthentication {
			return s.compileBackendAuthentication(ctx, backend.ResourceName(), backend.securityPolicy, backend.deleting)
		}, krt.WithStop(ctx.Done()), krt.WithName("gateway/mcp-authentications"))
	s.mcpAuthSync = watchCompilation(s.mcpAuthentications, queue)
}

func (s *compilationSource) waitForAuthentications(ctx context.Context) error {
	if !s.authSync.WaitUntilSynced(ctx.Done()) {
		return fmt.Errorf("wait for model authentication bindings: %w", ctx.Err())
	}

	if !s.mcpAuthSync.WaitUntilSynced(ctx.Done()) {
		return fmt.Errorf("wait for MCP authentication bindings: %w", ctx.Err())
	}

	return nil
}

func (s *compilationSource) compileBackendAuthentication(
	ctx krt.HandlerContext,
	name string,
	policy backendSecurityPolicy,
	deleting bool,
) *backendAuthentication {
	if deleting {
		return nil
	}

	result := &backendAuthentication{name: name, policy: policy}
	if policy.secretKey != "" {
		// 缺失时也记录查询，后续创建同名 Secret 会重新计算认证。
		if secret := krt.FetchOne(ctx, s.secrets.projected, krt.FilterKey(policy.secretKey)); secret != nil {
			result.secret = *secret
		}
	}

	return result
}

// currentAuthentication 核对计算结果使用的是当前策略和凭据内容。
func (s *compilationSource) currentAuthentication(
	found **backendAuthentication,
	policy backendSecurityPolicy,
	secrets map[string]*credentialSecret,
) (*backendAuthentication, error) {
	if found == nil || (*found).policy != policy {
		return nil, errCompilationPending
	}

	key := policy.secretKey
	if key == "" {
		return *found, nil
	}

	// 同一批次只取一次共享 Secret，以免模型与 MCP 观察到不同轮转版本。
	current, seen := secrets[key]
	if !seen {
		if secret := s.secrets.projected.GetKey(key); secret != nil {
			current = *secret
		}

		secrets[key] = current
	}

	// 中间版本被合并时，krt 可能保留内容相同的旧结果。
	compiled := (*found).secret
	if (compiled == nil) != (current == nil) ||
		(compiled != nil && (compiled.valid != current.valid || compiled.apiKey != current.apiKey)) {
		return nil, errCompilationPending
	}

	return *found, nil
}

func compileBackendSecurityPolicy(key client.ObjectKey, policy *gatewayv1alpha1.UpstreamSecurityPolicy) backendSecurityPolicy {
	if policy == nil {
		return backendSecurityPolicy{}
	}

	internal := gateway.UpstreamSecurityPolicy{Type: gateway.UpstreamSecurityPolicyType(policy.Type)}
	if policy.APIKey != nil {
		internal.APIKey = &gateway.UpstreamAPIKeyAuth{
			SecretRef: gateway.LocalSecretReference{Name: policy.APIKey.SecretRef.Name},
			Header:    policy.APIKey.Header,
			Prefix:    policy.APIKey.Prefix,
		}
	}

	if len(validation.ValidateUpstreamSecurityPolicy(&internal, field.NewPath("securityPolicy"))) != 0 {
		return backendSecurityPolicy{hasSecurityPolicy: true, policyInvalid: true}
	}

	secretKey := path.Join(key.Namespace, policy.APIKey.SecretRef.Name)
	header, prefix := validation.ResolveUpstreamAPIKeyHeader(policy.APIKey.Header, policy.APIKey.Prefix)

	return backendSecurityPolicy{
		authRef:           "authentication/" + secretKey,
		authHeader:        header,
		authPrefix:        prefix,
		secretKey:         secretKey,
		hasSecurityPolicy: true,
	}
}
