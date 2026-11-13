package gateway

import (
	"path"

	"istio.io/istio/pkg/kube/krt"

	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
)

// modelAuthentication 是单个 AIBackend 的认证裁决。
// 无策略时匿名；冲突时 unavailable；已有策略但 Secret 失效时保留引用并撤销认证资源。
// backend、policies 与 secret 同时用于发布前的依赖收敛核对，不能修改借用的集合对象。
type modelAuthentication struct {
	backend     *modelBackend
	policies    []*gatewayv1alpha1.BackendSecurityPolicy
	secret      *credentialSecret
	reference   string
	unavailable bool
}

// ResourceName 将认证裁决关联到 AIBackend，密钥轮换不改变这个关联。
func (a *modelAuthentication) ResourceName() string {
	return a.backend.ResourceName()
}

func (s *compilationSource) compileModelAuthentication(ctx krt.HandlerContext, backend *modelBackend) *modelAuthentication {
	authentication := &modelAuthentication{backend: backend, unavailable: backend.deleting}
	if backend.deleting {
		return authentication
	}

	authentication.policies = krt.Fetch(ctx, s.securityPolicies.projected, krt.FilterIndex(s.policiesByTarget, backend.key))
	if len(authentication.policies) == 0 {
		return authentication
	}

	if len(authentication.policies) > 1 {
		authentication.unavailable = true

		return authentication
	}

	policy := authentication.policies[0]
	key := path.Join(policy.Namespace, policy.Spec.APIKey.SecretRef.Name)
	authentication.reference = "authentication/" + key
	if secret := krt.FetchOne(ctx, s.secrets.projected, krt.FilterKey(key)); secret != nil {
		authentication.secret = *secret
	}

	return authentication
}

// readAuthentications 核对计算结果仍对应当前已观察到的依赖；收敛期间保留上次 AI 输出。
// 这里只比较依赖身份，不重算策略裁决；普通 HTTP 发布不依赖本结果。
func (s *compilationSource) readAuthentications() (map[string]*modelAuthentication, error) {
	bindings := make(map[string]*modelAuthentication)
	for _, backend := range s.aiBackends.projected.List() {
		found := s.authentications.GetKey(backend.ResourceName())
		if found == nil || (*found).backend != backend {
			return nil, errCompilationPending
		}

		bound := *found
		if !backend.deleting {
			policies := s.policiesByTarget.Lookup(backend.key)
			if !sameAuthenticationPolicies(bound.policies, policies) {
				return nil, errCompilationPending
			}

			if len(policies) == 1 {
				key := path.Join(policies[0].Namespace, policies[0].Spec.APIKey.SecretRef.Name)
				var current *credentialSecret
				if secret := s.secrets.projected.GetKey(key); secret != nil {
					current = *secret
				}

				if bound.secret != current {
					return nil, errCompilationPending
				}
			}
		}

		bindings[backend.ResourceName()] = bound
	}

	return bindings, nil
}

func sameAuthenticationPolicies(a, b []*gatewayv1alpha1.BackendSecurityPolicy) bool {
	if len(a) != len(b) {
		return false
	}

	byName := make(map[string]*gatewayv1alpha1.BackendSecurityPolicy, len(a))
	for _, policy := range a {
		byName[policy.Name] = policy
	}

	for _, policy := range b {
		if byName[policy.Name] != policy {
			return false
		}
	}

	return true
}
