package gateway

import (
	"path"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/lgc202/ingate/internal/pkg/aidataplane"
	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
)

// listenerEntry 保存集中裁决后通过的一个入口。
type listenerEntry struct {
	origin   metav1.ObjectMeta
	listener gatewayv1alpha1.Listener
}

// entryTable 保存进入 AI ADS 的入口与有序匹配结果。
type entryTable struct {
	entry  *listenerEntry
	ai     aidataplane.Host
	models []*modelRoute
	mcps   map[string]*mcpRoute
}

// ResourceName 与数据面协议中的 Gateway Listener 名称一致。
func (e *listenerEntry) ResourceName() string {
	return path.Join("gateway", e.origin.Namespace, e.origin.Name, "listener", e.listener.Name)
}
