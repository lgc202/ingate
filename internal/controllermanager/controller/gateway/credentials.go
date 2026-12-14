package gateway

import (
	"crypto/x509"
	"path"
	"regexp"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/validation/field"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/lgc202/ingate/internal/controllermanager/dataplane"
	"github.com/lgc202/ingate/internal/pkg/tlscert"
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
	policy backendSecurityPolicy
	secret *credentialSecret
}

// credentialSecret 保存已校验的只读凭据；状态只读取 valid，认证资源编译读取 apiKey。
// 私有密钥字段不能写入日志或调试转储。
type credentialSecret struct {
	key       client.ObjectKey
	valid     bool
	apiKey    string
	tls       *dataplane.ListenerTLSSettings
	leaf      *x509.Certificate
	notBefore time.Time
	notAfter  time.Time
}

const consumerKeyHashPrefix = "sha256:"

// Bearer token 的字符与尾部填充规则来自 RFC 6750 第 2.1 节。
var bearerToken = regexp.MustCompile(`^[A-Za-z0-9._~+/-]+=*$`)

// compiledConsumerKey 保存可核验的密钥摘要及调用方引用。
type compiledConsumerKey struct {
	key          client.ObjectKey
	valid        bool
	keyHash      string
	consumerName string
	consumerUID  types.UID
	expiresAt    *time.Time
}

// compiledConsumerRateLimit 保存调用方实例跨路由共享的限流配置。
type compiledConsumerRateLimit struct {
	namespace    string
	consumerName string
	consumerUID  types.UID
	rateLimit    *gatewayv1alpha1.RateLimitConfig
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

func compileCredentialSecret(secret *corev1.Secret) *credentialSecret {
	compiled := &credentialSecret{
		key: client.ObjectKeyFromObject(secret),
		valid: secret.DeletionTimestamp.IsZero() && secret.Type == corev1.SecretTypeOpaque &&
			bearerToken.Match(secret.Data["apiKey"]),
	}

	if compiled.valid {
		compiled.apiKey = string(secret.Data["apiKey"])
	}

	if secret.Type == corev1.SecretTypeTLS && secret.DeletionTimestamp.IsZero() {
		cert := secret.Data[corev1.TLSCertKey]
		key := secret.Data[corev1.TLSPrivateKeyKey]
		if chain, err := tlscert.Parse(cert, key); err == nil {
			compiled.leaf = chain.Leaf
			compiled.notBefore = chain.NotBefore
			compiled.notAfter = chain.NotAfter
			compiled.tls = &dataplane.ListenerTLSSettings{
				Name: path.Join("tls", compiled.ResourceName()), Certificate: string(chain.PEM), PrivateKey: string(key),
			}
		}
	}

	return compiled
}

// ResourceName 让缺失与后续创建的 Secret 使用同一个 Namespace/name 依赖键。
func (s *credentialSecret) ResourceName() string {
	return path.Join(s.key.Namespace, s.key.Name)
}

// ResourceName 返回 Namespace/name 形式的依赖键。
func (k *compiledConsumerKey) ResourceName() string {
	return path.Join(k.key.Namespace, k.key.Name)
}

// ResourceName 返回 Namespace/name 形式的依赖键。
func (l *compiledConsumerRateLimit) ResourceName() string {
	return path.Join(l.namespace, l.consumerName)
}

func projectConsumer(consumer *gatewayv1alpha1.Consumer) *gatewayv1alpha1.Consumer {
	meta := projectForwardingMeta(consumer)
	meta.UID = consumer.UID

	return &gatewayv1alpha1.Consumer{
		ObjectMeta: meta,
		Spec: gatewayv1alpha1.ConsumerSpec{
			RateLimit: cloneRateLimitConfig(consumer.Spec.RateLimit),
		},
	}
}

func compileConsumerKey(key *gatewayv1alpha1.ConsumerKey) *compiledConsumerKey {
	hash, ok := strings.CutPrefix(key.Spec.KeyHash, consumerKeyHashPrefix)
	compiled := &compiledConsumerKey{key: client.ObjectKeyFromObject(key)}
	if !key.DeletionTimestamp.IsZero() || !key.Spec.Enabled || !ok || len(hash) != 64 ||
		key.Spec.ConsumerName == "" || len(key.OwnerReferences) != 1 || key.OwnerReferences[0].UID == "" {
		return compiled
	}

	compiled.valid = true
	compiled.keyHash = hash
	compiled.consumerName = key.Spec.ConsumerName
	compiled.consumerUID = key.OwnerReferences[0].UID
	if key.Spec.ExpiresAt != nil && !key.Spec.ExpiresAt.IsZero() {
		expires := key.Spec.ExpiresAt.UTC()
		compiled.expiresAt = &expires
	}

	return compiled
}
