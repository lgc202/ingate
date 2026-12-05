package gateway

import (
	"path"
	"strings"
	"time"

	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"

	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
)

const consumerKeyHashPrefix = "sha256:"

// compiledConsumerKey 保存可核验的密钥摘要及调用方引用。
type compiledConsumerKey struct {
	key          client.ObjectKey
	valid        bool
	keyHash      string
	consumerName string
	consumerUID  types.UID
	expiresAt    *time.Time
}

// ResourceName 返回 Namespace/name 形式的依赖键。
func (k *compiledConsumerKey) ResourceName() string {
	return path.Join(k.key.Namespace, k.key.Name)
}

func projectConsumer(consumer *gatewayv1alpha1.Consumer) *gatewayv1alpha1.Consumer {
	meta := projectForwardingMeta(consumer)
	meta.UID = consumer.UID

	return &gatewayv1alpha1.Consumer{ObjectMeta: meta}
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
