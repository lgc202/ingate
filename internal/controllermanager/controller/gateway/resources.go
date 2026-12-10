package gateway

import (
	"cmp"
	"slices"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
)

// resources 保存一次拓扑编译需要的只读运行投影。
type resources struct {
	gateways    gatewayv1alpha1.GatewayList
	httpRoutes  []*httpRoute
	backends    []*networkBackend
	aiBackends  []*modelBackendBinding
	mcpBackends []*mcpBackendBinding
	modelRoutes []*modelRoute
	mcpRoutes   []*mcpRoute
}

// resolution 是本轮配置及父引用状态，不代表数据面已 ACK。
type resolution struct {
	gateways         []*gatewayv1alpha1.Gateway
	backends         []*networkBackend
	bindings         []httpRouteBinding
	gatewayConflicts []gatewayConflict
	parents          []httpRouteParentResolution
}

// resolve 就地排序本轮快照拥有的 HTTPRoute 切片；引用失效不移除路径匹配。
func resolve(
	gateways []gatewayv1alpha1.Gateway,
	routes []*httpRoute,
	backends []*networkBackend,
) resolution {
	slices.SortFunc(routes, func(a, b *httpRoute) int { return compareMeta(a.ObjectMeta, b.ObjectMeta) })

	var result resolution
	result.selectGateways(gateways)
	result.selectHTTPRoutes(routes, backends)

	return result
}

func compareMeta(a, b metav1.ObjectMeta) int {
	if order := a.CreationTimestamp.Compare(b.CreationTimestamp.Time); order != 0 {
		return order
	}

	if order := cmp.Compare(a.Namespace, b.Namespace); order != 0 {
		return order
	}

	return cmp.Compare(a.Name, b.Name)
}
