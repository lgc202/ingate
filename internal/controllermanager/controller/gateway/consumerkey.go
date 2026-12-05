package gateway

import (
	"path"
	"slices"
	"strings"
	"time"

	"sigs.k8s.io/controller-runtime/pkg/client"

	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
)

const consumerKeyHashPrefix = "sha256:"

// compiledConsumerKey 保存已校验且启用的下游虚拟 API Key 摘要与授权边界。
type compiledConsumerKey struct {
	key           client.ObjectKey
	valid         bool
	keyHash       string
	allowedModels []string
	expiresAt     *time.Time
}

func compileConsumerKey(key *gatewayv1alpha1.ConsumerKey) *compiledConsumerKey {
	hash, ok := strings.CutPrefix(key.Spec.KeyHash, consumerKeyHashPrefix)
	compiled := &compiledConsumerKey{
		key:   client.ObjectKeyFromObject(key),
		valid: key.DeletionTimestamp.IsZero() && key.Spec.Enabled && ok && len(hash) == 64,
	}
	if !compiled.valid {
		return compiled
	}

	compiled.keyHash = hash
	if len(key.Spec.AllowedModels) > 0 {
		compiled.allowedModels = slices.Clone(key.Spec.AllowedModels)
		slices.Sort(compiled.allowedModels)
	}

	if key.Spec.ExpiresAt != nil && !key.Spec.ExpiresAt.IsZero() {
		expires := key.Spec.ExpiresAt.UTC()
		compiled.expiresAt = &expires
	}

	return compiled
}

// ResourceName 返回 Namespace/name 形式的依赖键。
func (k *compiledConsumerKey) ResourceName() string {
	return path.Join(k.key.Namespace, k.key.Name)
}
