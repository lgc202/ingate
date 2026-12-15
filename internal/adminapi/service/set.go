// Package service 实现 Admin API 的核心业务逻辑，不依赖传输框架或底层数据库驱动。
package service

import (
	"github.com/lgc202/ingate/internal/adminapi/errno"
	"github.com/lgc202/ingate/internal/adminapi/store"
	"github.com/lgc202/ingate/internal/adminapi/types"
	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
)

// Set 保存 Admin API 装配完成的全部业务服务，供 HTTP/gRPC Server、离线任务和测试共用。
type Set struct {
	AccessLog   *AccessLog
	Account     *Account
	Gateway     *CRUD[gatewayv1alpha1.GatewaySpec, types.ListParams]
	HTTPRoute   *CRUD[gatewayv1alpha1.HTTPRouteSpec, types.RouteListParams]
	Backend     *CRUD[gatewayv1alpha1.BackendSpec, types.ListParams]
	AIBackend   *AIBackend
	ModelRoute  *CRUD[gatewayv1alpha1.ModelRouteSpec, types.RouteListParams]
	MCPBackend  *MCPBackend
	MCPRoute    *CRUD[gatewayv1alpha1.MCPRouteSpec, types.RouteListParams]
	Namespace   *Namespace
	Credential  *Credential
	Consumer    *CRUD[gatewayv1alpha1.ConsumerSpec, types.CursorParams]
	ConsumerKey *ConsumerKey
}

// NewSet 按存储门面一次性装配全部业务服务。
func NewSet(stores store.Set) *Set {
	var accounts *Account
	if stores.Accounts != nil && stores.Sessions != nil {
		accounts = NewAccount(stores.Accounts, stores.Sessions)
	}

	return &Set{
		AccessLog:   NewAccessLog(stores.AccessLogs),
		Account:     accounts,
		Gateway:     NewCRUD[gatewayv1alpha1.GatewaySpec](stores.Gateways, "gateway", errno.Gateway),
		HTTPRoute:   NewCRUD[gatewayv1alpha1.HTTPRouteSpec](stores.HTTPRoutes, "httproute", errno.HTTPRoute),
		Backend:     NewCRUD[gatewayv1alpha1.BackendSpec](stores.Backends, "backend", errno.Backend),
		AIBackend:   NewAIBackend(stores.AIBackends, stores.Backends, stores.Credentials),
		ModelRoute:  NewCRUD[gatewayv1alpha1.ModelRouteSpec](stores.ModelRoutes, "modelroute", errno.ModelRoute),
		MCPBackend:  NewMCPBackend(stores.MCPBackends, stores.Backends, stores.Credentials),
		MCPRoute:    NewCRUD[gatewayv1alpha1.MCPRouteSpec](stores.MCPRoutes, "mcproute", errno.MCPRoute),
		Namespace:   NewNamespace(stores.Namespaces),
		Credential:  NewCredential(stores.Credentials),
		Consumer:    NewCRUD[gatewayv1alpha1.ConsumerSpec](stores.Consumers, "consumer", errno.Consumer),
		ConsumerKey: NewConsumerKey(stores.ConsumerKeys, stores.Consumers),
	}
}
