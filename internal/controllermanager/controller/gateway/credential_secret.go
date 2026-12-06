package gateway

import (
	"crypto/x509"
	"path"
	"regexp"
	"time"

	corev1 "k8s.io/api/core/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/lgc202/ingate/internal/controllermanager/dataplane"
	"github.com/lgc202/ingate/internal/pkg/tlscert"
)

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

// Bearer token 的字符与尾部填充规则来自 RFC 6750 第 2.1 节。
var bearerToken = regexp.MustCompile(`^[A-Za-z0-9._~+/-]+=*$`)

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
